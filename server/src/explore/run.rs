//! Running a read: the range checked and shortened to what is kept, then a
//! page of rows and the histogram read from ClickHouse side by side.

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
use crate::clickhouse::{self, ClickHouseError};
use crate::history::{self, Labeler};
use crate::store::Store;

/// About how many steps a histogram has.
pub const HISTOGRAM_BARS: i64 = 60;
/// How far past now a range may end.
pub const MAX_AHEAD: time::Duration = time::Duration::HOUR;

/// Why a run has no answer.
#[derive(Debug, thiserror::Error)]
pub enum RunError {
    /// The request can't be answered as written; the explorer shows it.
    #[error(transparent)]
    Query(#[from] QueryError),
    #[error("read the store")]
    Store(#[from] sqlx::Error),
    /// ClickHouse failed in a way the query can't fix.
    #[error("read clickhouse")]
    ClickHouse(#[source] ClickHouseError),
}

/// Runs `req` in `project`, or the fleet for `None`.
pub async fn run(
    ch: &clickhouse::Client,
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
    let (rows, cells) = tokio::try_join!(read_page(ch, &plan), cells).map_err(read_error)?;
    let steps = if histogram {
        (span + step - 1) / step
    } else {
        0
    };
    let buckets = buckets(cells, from.unix_timestamp(), step, steps);

    let page = Paged::of(&rows, &plan, &req.after, from.unix_timestamp());
    let mut names = Labeler::new(store.clone());
    let mut out = Vec::with_capacity(page.rows.len());
    for row in page.rows {
        out.push(row.to_json(source, &mut names).await?);
    }
    Ok(QueryResult {
        source,
        rows: out,
        before: page.before,
        after: page.after,
        oldest: page.oldest,
        from: from.unix_timestamp(),
        to: to.unix_timestamp(),
        histogram: QueryHistogram { step, buckets },
        warnings,
    })
}

/// The range `from..to` (Unix seconds) checked, and shortened to what
/// `source` keeps, with the warnings that says so.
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

/// The histogram: `steps` steps of `step` seconds from `from`, with the
/// cells' counts by group.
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

/// The page out of the rows read: newest first, and the cursors for each
/// end.
struct Paged<'a> {
    rows: Vec<&'a Row>,
    before: Option<String>,
    after: Option<String>,
    oldest: Option<i64>,
}

impl<'a> Paged<'a> {
    /// `rows` in the order `plan` read them. The rows at the cursor that
    /// earlier pages returned are dropped, then the one past the limit.
    /// `asked_after` is the request's `after`; `from` the range's start.
    fn of(rows: &'a [Row], plan: &Plan, asked_after: &str, from: i64) -> Self {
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
        // Cursors for each end, in the order read.
        let (first, last) = (!rows.is_empty())
            .then(|| {
                (
                    cursor_at(rows, 0, page.cursor),
                    cursor_at(rows, rows.len() - 1, page.cursor),
                )
            })
            .unzip();
        let mut rows: Vec<&Row> = rows.iter().collect();
        let (before, after, oldest) = if page.after {
            rows.reverse();
            (first, last.or_else(|| Some(asked_after.to_owned())), None)
        } else if more {
            (last, first, None)
        } else {
            (None, first, Some(from))
        };
        Self {
            rows,
            before,
            after,
            oldest,
        }
    }
}

/// Unix seconds as a time, held to the years a time can have.
fn unix(secs: i64) -> OffsetDateTime {
    OffsetDateTime::from_unix_timestamp(secs).unwrap_or_else(|_| {
        if secs < 0 {
            PrimitiveDateTime::MIN.assume_utc()
        } else {
            PrimitiveDateTime::MAX.assume_utc()
        }
    })
}

/// The page's rows: first the timestamp of the last row it could need, then
/// whole rows from there on.
async fn read_page(ch: &clickhouse::Client, plan: &Plan) -> Result<Vec<Row>, ClickHouseError> {
    #[derive(Deserialize)]
    struct Cut {
        t: i64,
    }
    let (sql, params) = plan.cutoff_sql();
    let cut = ch.query::<Cut>(&sql, &params).await?;
    let (sql, params) = plan.rows_sql(cut.first().map(|c| c.t));
    ch.query::<Row>(&sql, &params).await
}

/// The cursor for `rows[i]`: how many rows with its timestamp and hash this
/// page holds, and the earlier pages' if `cur` is the same row.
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

/// A read's failure as the run answers it. A limit ClickHouse hit is an
/// [`QueryError`] that says what to change; ClickHouse's own words aren't passed
/// on. Anything else, such as ClickHouse not answering, comes back as it is.
fn read_error(err: ClickHouseError) -> RunError {
    match err.limit() {
        Some(limit) => RunError::Query(QueryError::new(
            QueryErrorCode::Limit,
            format!("{} Narrow the range or pick a service.", limit.says()),
        )),
        None => RunError::ClickHouse(err),
    }
}

/// A histogram cell: step `b`, group `g`, `n` rows.
#[derive(Deserialize)]
struct Cell {
    b: i64,
    g: String,
    n: i64,
}

/// A row as the rows query reads it; a source fills only its own columns.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Row {
    #[serde(rename = "row_ts")]
    ts: i64,
    #[serde(rename = "row_hash")]
    hash: u64,
    server_id: Uuid,
    service_id: Uuid,
    deployment_id: Uuid,
    replica: String,
    stream: String,
    level: String,
    message: String,
    attributes: BTreeMap<String, String>,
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

impl Row {
    /// The row as the API returns it: its id (also its cursor), its time
    /// with nanoseconds, and its source's fields, with services and servers
    /// named as history names them, beside their ids.
    async fn to_json(
        &self,
        source: QuerySource,
        names: &mut Labeler,
    ) -> Result<BTreeMap<String, Json>, sqlx::Error> {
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
        if source == QuerySource::BuildLogs {
            put("level", json!(self.level));
            put("message", json!(self.message));
            return Ok(out);
        }
        put("server", json!(names.server(self.server_id).await?));
        put("server_id", json!(self.server_id));
        put("replica", json!(self.replica));
        match source {
            QuerySource::Logs => {
                put("level", json!(self.level));
                put("stream", json!(self.stream));
                put("message", json!(self.message));
                put("attributes", json!(self.attributes));
            }
            QuerySource::Http => {
                put("status", json!(self.status));
                put("method", json!(self.method));
                put("host", json!(self.host));
                put("path", json!(self.path));
                put("query", json!(self.query));
                put("duration_us", json!(self.duration_us));
                put("client_ip", json!(self.client_ip));
                put("country", json!(self.country));
                put("user_agent", json!(self.user_agent));
                put("proto", json!(self.proto));
                put("rx_bytes", json!(self.rx_bytes));
                put("tx_bytes", json!(self.tx_bytes));
                put("cf_ray", json!(self.cf_ray));
                put("trace", json!(self.trace));
            }
            QuerySource::BuildLogs => {}
        }
        Ok(out)
    }
}
