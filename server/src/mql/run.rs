//! Running a query: the range checked and shortened to what is kept, the
//! scope's names loaded, then a page of rows and the histogram read from
//! ClickHouse side by side.

use std::collections::{BTreeMap, HashMap};
use std::str::FromStr;
use std::time::Duration;

use serde::{Deserialize, Deserializer};
use serde_json::{Value as Json, json};
use time::format_description::well_known::Rfc3339;
use time::{OffsetDateTime, PrimitiveDateTime};

use super::compile::{Page, Plan, Scope};
use super::cursor::Cursor;
use super::fields::Source;
use super::parser::parse;
use super::{Code, Error};
use crate::clickhouse::{self, ClickHouseError};
use crate::history::{self, Labeler};
use crate::report::report;
use crate::store::Store;

/// About how many steps a histogram has.
pub const HISTOGRAM_BARS: i64 = 60;
/// How far past now a range may end.
pub const MAX_AHEAD: time::Duration = time::Duration::HOUR;

/// A query to run over a range, in a project or the fleet.
#[derive(Clone, Debug)]
pub struct Request {
    /// The project, or `None` for the fleet.
    pub project: Option<i64>,
    pub query: String,
    /// Unix seconds.
    pub from: i64,
    /// Unix seconds; rows before it.
    pub to: i64,
    pub page: Page,
    /// Whether to count the histogram; without it the answer has its step
    /// and no buckets.
    pub histogram: bool,
}

/// A page of rows, newest first, and the histogram of every row the query
/// keeps in the range.
#[derive(Clone, Debug)]
pub struct Answer {
    pub source: Source,
    /// Each row's fields by name; see [`Source::columns`].
    pub rows: Vec<BTreeMap<String, Json>>,
    /// The cursor for older rows, when there are more.
    pub before: Option<String>,
    /// The cursor for newer rows: the newest row's.
    pub after: Option<String>,
    /// The range's start, Unix seconds, once the page reaches it.
    pub oldest: Option<i64>,
    /// The range read, after shortening, in Unix seconds.
    pub from: i64,
    pub to: i64,
    /// The histogram's step, in seconds.
    pub step: i64,
    pub buckets: Vec<Bucket>,
    pub warnings: Vec<String>,
}

/// One step of the histogram: its start in Unix seconds and the rows in it
/// by level or status class.
#[derive(Clone, Debug)]
pub struct Bucket {
    pub t: i64,
    pub counts: BTreeMap<String, u64>,
}

/// Why a run has no answer.
#[derive(Debug, thiserror::Error)]
pub enum RunError {
    /// The query or request can't be answered as written; the explorer
    /// shows it.
    #[error(transparent)]
    Query(#[from] Error),
    #[error("read the store")]
    Store(#[from] sqlx::Error),
    /// ClickHouse failed in a way the query can't fix.
    #[error("read clickhouse")]
    ClickHouse(#[source] ClickHouseError),
}

/// Parses and runs `req`.
pub async fn run(ch: &clickhouse::Client, store: &Store, req: Request) -> Result<Answer, RunError> {
    let q = parse(&req.query)?;
    req.page.check()?;
    let source = q.source();
    let (from, to, warnings) = range(store, source, req.from, req.to).await?;
    let scope = load_scope(store, req.project).await?;
    let plan = Plan::prepare(&q, &scope, from, to, &req.page)?;
    let span = (to - from).whole_seconds();
    let step = ((span + HISTOGRAM_BARS - 1) / HISTOGRAM_BARS).max(1);

    // The histogram is read beside the page; either failing stops both.
    let histogram = async {
        if !req.histogram {
            return Ok(Vec::new());
        }
        let (sql, params) = plan.histogram_sql(step);
        ch.query::<Cell>(&sql, &params).await
    };
    let (rows, cells) = tokio::try_join!(read_page(ch, &plan), histogram).map_err(read_error)?;
    let steps = if req.histogram {
        (span + step - 1) / step
    } else {
        0
    };
    let buckets = buckets(cells, from.unix_timestamp(), step, steps);

    let page = Paged::of(&rows, &plan, &req.page.after, from.unix_timestamp());
    let mut names = Labeler::new(store.clone());
    let mut out = Vec::with_capacity(page.rows.len());
    for row in page.rows {
        out.push(row.to_json(source, &mut names).await?);
    }
    Ok(Answer {
        source,
        rows: out,
        before: page.before,
        after: page.after,
        oldest: page.oldest,
        from: from.unix_timestamp(),
        to: to.unix_timestamp(),
        step,
        buckets,
        warnings,
    })
}

/// The range `from..to` (Unix seconds) checked, and shortened to what
/// `source` keeps, with the warnings that says so.
async fn range(
    store: &Store,
    source: Source,
    from: i64,
    to: i64,
) -> Result<(OffsetDateTime, OffsetDateTime, Vec<String>), RunError> {
    let table = source.table();
    let now = OffsetDateTime::now_utc();
    let (from, to) = (unix(from), unix(to));
    if from >= to {
        return Err(Error::request(Code::Range, "from must be before to").into());
    }
    if to > now + MAX_AHEAD {
        return Err(Error::request(Code::Range, "to can be at most an hour from now").into());
    }
    let retention = history::retention(store).await?;
    let (from, warnings) = history::shorten(&[table], from, now, Duration::from_secs(1), retention);
    if from >= to {
        return Err(Error::request(
            Code::Range,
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
fn buckets(cells: Vec<Cell>, from: i64, step: i64, steps: i64) -> Vec<Bucket> {
    let mut buckets: Vec<Bucket> = (0..steps)
        .map(|i| Bucket {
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
        #[serde(deserialize_with = "lenient")]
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

/// A read's failure as the run answers it. A limit ClickHouse hit, or a
/// query it refused, is an [`Error`] that says what to change; ClickHouse's
/// own words aren't passed on. Anything else, such as ClickHouse not
/// answering, comes back as it is.
fn read_error(err: ClickHouseError) -> RunError {
    const NARROW: &str = "Narrow the range or add a filter, such as service=…";
    let limit = |message: String| RunError::Query(Error::request(Code::Limit, message));
    if matches!(err, ClickHouseError::TooLarge) {
        return limit(format!("The page is too large to read. {NARROW}"));
    }
    let msg = report(&err);
    let has = |code: &str| msg.contains(code);
    if has("TIMEOUT_EXCEEDED") {
        limit(format!("The query ran past 15 seconds. {NARROW}"))
    } else if has("MEMORY_LIMIT_EXCEEDED") {
        limit(format!(
            "The query needed more than 1 GiB of memory. {NARROW}"
        ))
    } else if has("CANNOT_COMPILE_REGEXP") {
        RunError::Query(Error::request(
            Code::BadValue,
            "ClickHouse can't use one of this query's regular expressions. Simplify it.",
        ))
    } else if [
        "TOO_MANY_ROWS",
        "TOO_MANY_BYTES",
        "QUERY_IS_TOO_LARGE",
        "TOO_DEEP",
        "TOO_BIG_AST",
        "TOO_LARGE",
    ]
    .into_iter()
    .any(has)
    {
        limit(
            "The query is too large for ClickHouse. Narrow the range or use fewer terms."
                .to_owned(),
        )
    } else {
        RunError::ClickHouse(err)
    }
}

/// The scope of a project, or of the fleet: the names its service and
/// server values may use.
async fn load_scope(store: &Store, project: Option<i64>) -> Result<Scope, sqlx::Error> {
    let mut services: HashMap<String, Vec<i64>> = HashMap::new();
    let named: Vec<(i64, String)> = match project {
        Some(id) => {
            sqlx::query_as::<_, (i64, String)>(
                "SELECT id, name FROM services WHERE project_id = $1",
            )
            .bind(id)
            .fetch_all(store.read())
            .await?
        }
        None => {
            sqlx::query_as::<_, (i64, String)>("SELECT id, name FROM services")
                .fetch_all(store.read())
                .await?
        }
    };
    for (id, name) in named {
        services.entry(name).or_default().push(id);
    }
    // Every server, deleted ones too: history outlives them.
    let mut servers: HashMap<String, Vec<i64>> = HashMap::new();
    for (id, name) in sqlx::query_as::<_, (i64, String)>("SELECT id, name FROM servers")
        .fetch_all(store.read())
        .await?
    {
        servers.entry(name).or_default().push(id);
    }
    Ok(Scope {
        project,
        services,
        servers,
    })
}

/// A histogram cell: step `b`, group `g`, `n` rows.
#[derive(Deserialize)]
struct Cell {
    #[serde(deserialize_with = "lenient")]
    b: i64,
    g: String,
    #[serde(deserialize_with = "lenient")]
    n: u64,
}

/// A row as the rows query reads it; a source fills only its own columns.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
struct Row {
    #[serde(rename = "row_ts", deserialize_with = "lenient")]
    ts: i64,
    #[serde(rename = "row_hash", deserialize_with = "lenient")]
    hash: u64,
    #[serde(deserialize_with = "lenient")]
    server_id: i64,
    #[serde(deserialize_with = "lenient")]
    service_id: i64,
    #[serde(deserialize_with = "lenient")]
    deployment_id: i64,
    replica: String,
    stream: String,
    level: String,
    message: String,
    attributes: BTreeMap<String, String>,
    method: String,
    host: String,
    path: String,
    query: String,
    #[serde(deserialize_with = "lenient")]
    status: u16,
    #[serde(deserialize_with = "lenient")]
    duration_us: u64,
    #[serde(deserialize_with = "lenient")]
    rx_bytes: u64,
    #[serde(deserialize_with = "lenient")]
    tx_bytes: u64,
    client_ip: String,
    country: String,
    user_agent: String,
    proto: String,
    cf_ray: String,
}

impl Row {
    /// The row as the API returns it: its id (also its cursor), its time
    /// with nanoseconds, and its source's fields, with services and servers
    /// named as history names them, beside their ids.
    async fn to_json(
        &self,
        source: Source,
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
        if source == Source::BuildLogs {
            put("level", json!(self.level));
            put("message", json!(self.message));
            return Ok(out);
        }
        put("server", json!(names.server(self.server_id).await?));
        put("server_id", json!(self.server_id));
        put("replica", json!(self.replica));
        match source {
            Source::Logs => {
                put("level", json!(self.level));
                put("stream", json!(self.stream));
                put("message", json!(self.message));
                put("attributes", json!(self.attributes));
            }
            Source::Http => {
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
            }
            Source::BuildLogs => {}
        }
        Ok(out)
    }
}

/// A number ClickHouse wrote as a JSON number, or as a string as it does
/// 64-bit integers unless told otherwise.
fn lenient<'de, D, T>(d: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: FromStr + Deserialize<'de>,
{
    #[derive(Deserialize)]
    #[serde(untagged)]
    enum Either<T> {
        Number(T),
        Text(String),
    }
    match Either::<T>::deserialize(d)? {
        Either::Number(n) => Ok(n),
        Either::Text(s) => s
            .parse()
            .map_err(|_| serde::de::Error::custom(format!("{s:?} isn't a number"))),
    }
}
