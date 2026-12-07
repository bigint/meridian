use std::collections::BTreeMap;
use std::time::Duration;
use uuid::Uuid;

use serde::Deserialize;
use serde_json::{Value as Json, json};
use time::format_description::well_known::Rfc3339;
use time::{OffsetDateTime, PrimitiveDateTime};

use super::compile::Plan;
use super::cursor::Cursor;
use crate::api::model::{
    HistoryWarning, QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryRequest,
    QueryResult, QuerySource,
};
use crate::clickhouse::{ClickHouseError, Client};
use crate::history::{self, Labeler};
use crate::store::Store;

pub const HISTOGRAM_BARS: i64 = 60;
pub const MAX_AHEAD: time::Duration = time::Duration::HOUR;

#[derive(Debug, thiserror::Error)]
pub enum RunError {
    #[error(transparent)]
    Query(#[from] QueryError),
    #[error("read the store")]
    Store(#[from] sqlx::Error),
    #[error("read clickhouse")]
    ClickHouse(#[source] ClickHouseError),
}

pub async fn run(
    ch: &Client,
    store: &Store,
    project: Option<Uuid>,
    req: &QueryRequest,
) -> Result<QueryResult, RunError> {
    let source = req.source;
    let histogram = req.histogram.unwrap_or(true);
    let (from, to, warnings) = range(store, source, req.from, req.to).await?;
    let plan = Plan::prepare(req, project, from, to)?;
    let span = (to - from).whole_seconds();
    let step = ((span + HISTOGRAM_BARS - 1) / HISTOGRAM_BARS).max(1);

    // The histogram is read beside the page; either failing stops both.
    let cells = async {
        if !histogram {
            return Ok(Vec::new());
        }
        let (sql, params) = plan.histogram_sql(step);
        ch.query::<Cell>(&sql, &params).await
    };
    let (rows, cells) =
        tokio::try_join!(read_page(ch, &plan, source), cells).map_err(read_error)?;
    let steps = if histogram {
        (span + step - 1) / step
    } else {
        0
    };
    let buckets = buckets(cells, from.unix_timestamp(), step, steps);

    let page = Paged::of(&rows, &plan, from.unix_timestamp());
    let mut names = Labeler::new(store.clone());
    let mut out = Vec::with_capacity(page.rows.len());
    for row in page.rows {
        out.push(row.to_json(&mut names).await?);
    }
    Ok(QueryResult {
        source,
        rows: out,
        before: page.before,
        oldest: page.oldest,
        from: from.unix_timestamp(),
        to: to.unix_timestamp(),
        histogram: QueryHistogram { step, buckets },
        warnings,
    })
}

async fn range(
    store: &Store,
    source: QuerySource,
    from: i64,
    to: i64,
) -> Result<(OffsetDateTime, OffsetDateTime, Vec<HistoryWarning>), RunError> {
    let table = source.table();
    let now = OffsetDateTime::now_utc();
    let (from, to) = (unix(from), unix(to));
    if from >= to {
        return Err(QueryError::new(QueryErrorCode::Range, "from must be before to").into());
    }
    if to > now + MAX_AHEAD {
        return Err(
            QueryError::new(QueryErrorCode::Range, "to can be at most an hour from now").into(),
        );
    }
    let retention = history::retention(store).await?;
    let (from, warnings) = history::shorten(&[table], from, now, Duration::from_secs(1), retention);
    if from >= to {
        return Err(QueryError::new(
            QueryErrorCode::Range,
            format!(
                "{table} is kept for {} days, and this range ends before then. Pick a range after {}.",
                history::kept_days(table, retention),
                from.format(&Rfc3339).unwrap_or_default(),
            ),
        )
        .into());
    }
    Ok((from, to, warnings))
}

fn buckets(cells: Vec<Cell>, from: i64, step: i64, steps: i64) -> Vec<QueryBucket> {
    let mut buckets: Vec<QueryBucket> = (0..steps)
        .map(|i| QueryBucket {
            t: from + i * step,
            counts: BTreeMap::new(),
        })
        .collect();
    for cell in cells {
        if let Some(bucket) = usize::try_from(cell.b)
            .ok()
            .and_then(|b| buckets.get_mut(b))
        {
            *bucket.counts.entry(cell.g).or_default() += cell.n;
        }
    }
    buckets
}

struct Paged<'a> {
    rows: Vec<&'a Row>,
    before: Option<String>,
    oldest: Option<i64>,
}

impl<'a> Paged<'a> {
    // Drops the cursor's rows earlier pages returned, then the one past the limit.
    fn of(rows: &'a [Row], plan: &Plan, from: i64) -> Self {
        let page = plan.page();
        let mut rows = rows;
        if let Some(cur) = page.cursor {
            for _ in 0..cur.dup {
                match rows.split_first() {
                    Some((first, rest)) if first.ts == cur.ts && first.hash == cur.hash => {
                        rows = rest;
                    }
                    _ => break,
                }
            }
        }
        let more = rows.len() > usize::from(page.limit);
        if more {
            rows = &rows[..usize::from(page.limit)];
        }
        Self {
            rows: rows.iter().collect(),
            before: more.then(|| cursor_at(rows, rows.len() - 1, page.cursor)),
            oldest: (!more).then_some(from),
        }
    }
}

fn unix(secs: i64) -> OffsetDateTime {
    OffsetDateTime::from_unix_timestamp(secs).unwrap_or_else(|_| {
        if secs < 0 {
            PrimitiveDateTime::MIN.assume_utc()
        } else {
            PrimitiveDateTime::MAX.assume_utc()
        }
    })
}

async fn read_page(
    ch: &Client,
    plan: &Plan,
    source: QuerySource,
) -> Result<Vec<Row>, ClickHouseError> {
    #[derive(clickhouse::Row, Deserialize)]
    struct Cut {
        t: i64,
    }
    let mut cut = None;
    for since in plan.look_back() {
        let (sql, params) = plan.cutoff_sql(since);
        if let Some(found) = ch.query::<Cut>(&sql, &params).await?.first() {
            cut = Some(found.t);
            break;
        }
    }
    let (sql, params) = plan.rows_sql(cut);
    Ok(match source {
        QuerySource::Logs => rows(ch.query::<LogRow>(&sql, &params).await?),
        QuerySource::Http => rows(ch.query::<HttpRow>(&sql, &params).await?),
    })
}

fn rows<T: Into<Row>>(read: Vec<T>) -> Vec<Row> {
    read.into_iter().map(Into::into).collect()
}

fn cursor_at(rows: &[Row], i: usize, cur: Option<Cursor>) -> String {
    let row = &rows[i];
    let mut n = rows
        .iter()
        .filter(|r| r.ts == row.ts && r.hash == row.hash)
        .count();
    if let Some(cur) = cur.filter(|c| c.ts == row.ts && c.hash == row.hash) {
        n += usize::from(cur.dup);
    }
    Cursor {
        ts: row.ts,
        hash: row.hash,
        dup: u16::try_from(n).unwrap_or(u16::MAX),
    }
    .encode()
}

// ClickHouse's own words aren't passed on; a limit it hit says what to change.
fn read_error(err: ClickHouseError) -> RunError {
    match err.limit() {
        Some(limit) => RunError::Query(QueryError::new(
            QueryErrorCode::Limit,
            format!("{} Narrow the range or pick a service.", limit.says()),
        )),
        None => RunError::ClickHouse(err),
    }
}

#[derive(clickhouse::Row, Deserialize)]
struct Cell {
    b: i64,
    g: String,
    n: i64,
}

/// What logs and requests share; each source's own columns are in `fields`.
struct Row {
    ts: i64,
    hash: u64,
    server_id: Uuid,
    service_id: Uuid,
    deployment_id: Uuid,
    replica: String,
    fields: Vec<(&'static str, Json)>,
}

#[derive(clickhouse::Row, Deserialize)]
struct LogRow {
    row_ts: i64,
    row_hash: u64,
    #[serde(with = "clickhouse::serde::uuid")]
    server_id: Uuid,
    #[serde(with = "clickhouse::serde::uuid")]
    service_id: Uuid,
    #[serde(with = "clickhouse::serde::uuid")]
    deployment_id: Uuid,
    replica: String,
    stream: String,
    level: String,
    message: String,
    attributes: BTreeMap<String, String>,
}

impl From<LogRow> for Row {
    fn from(r: LogRow) -> Self {
        Self {
            ts: r.row_ts,
            hash: r.row_hash,
            server_id: r.server_id,
            service_id: r.service_id,
            deployment_id: r.deployment_id,
            replica: r.replica,
            fields: vec![
                ("level", json!(r.level)),
                ("stream", json!(r.stream)),
                ("message", json!(r.message)),
                ("attributes", json!(r.attributes)),
            ],
        }
    }
}

#[derive(clickhouse::Row, Deserialize)]
struct HttpRow {
    row_ts: i64,
    row_hash: u64,
    #[serde(with = "clickhouse::serde::uuid")]
    server_id: Uuid,
    #[serde(with = "clickhouse::serde::uuid")]
    service_id: Uuid,
    #[serde(with = "clickhouse::serde::uuid")]
    deployment_id: Uuid,
    replica: String,
    method: String,
    host: String,
    path: String,
    query: String,
    status: u16,
    duration_us: u64,
    rx_bytes: u64,
    tx_bytes: u64,
    client_ip: String,
    country: String,
    user_agent: String,
    proto: String,
    cf_ray: String,
    trace: String,
}

impl From<HttpRow> for Row {
    fn from(r: HttpRow) -> Self {
        Self {
            ts: r.row_ts,
            hash: r.row_hash,
            server_id: r.server_id,
            service_id: r.service_id,
            deployment_id: r.deployment_id,
            replica: r.replica,
            fields: vec![
                ("status", json!(r.status)),
                ("method", json!(r.method)),
                ("host", json!(r.host)),
                ("path", json!(r.path)),
                ("query", json!(r.query)),
                ("duration_us", json!(r.duration_us)),
                ("client_ip", json!(r.client_ip)),
                ("country", json!(r.country)),
                ("user_agent", json!(r.user_agent)),
                ("proto", json!(r.proto)),
                ("rx_bytes", json!(r.rx_bytes)),
                ("tx_bytes", json!(r.tx_bytes)),
                ("cf_ray", json!(r.cf_ray)),
                ("trace", json!(r.trace)),
            ],
        }
    }
}

impl Row {
    async fn to_json(&self, names: &mut Labeler) -> Result<BTreeMap<String, Json>, sqlx::Error> {
        let ts = OffsetDateTime::from_unix_timestamp_nanos(i128::from(self.ts))
            .ok()
            .and_then(|t| t.format(&Rfc3339).ok())
            .unwrap_or_default();
        let id = Cursor {
            ts: self.ts,
            hash: self.hash,
            dup: 1,
        }
        .encode();
        let mut out = BTreeMap::from([
            ("id".to_owned(), json!(id)),
            ("ts".to_owned(), json!(ts)),
            (
                "service".to_owned(),
                json!(names.service(self.service_id).await?),
            ),
            ("service_id".to_owned(), json!(self.service_id)),
            ("deployment".to_owned(), json!(self.deployment_id)),
        ]);
        let mut put = |key: &str, value: Json| {
            out.insert(key.to_owned(), value);
        };
        put("server", json!(names.server(self.server_id).await?));
        put("server_id", json!(self.server_id));
        put("replica", json!(self.replica));
        for (key, value) in &self.fields {
            put(key, value.clone());
        }
        Ok(out)
    }
}
