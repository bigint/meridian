//! Filters, a range and a page into the ClickHouse queries that read them.
//! The condition is written once; the cutoff, rows and histogram reads are
//! made from it.

use time::OffsetDateTime;
use uuid::Uuid;

use super::cursor::Cursor;
use super::fields::{Filters, Source};
use super::sql::Binds;
use super::{Code, Error};
use crate::clickhouse::Params;

/// Rows a page when the request leaves the limit out.
pub const DEFAULT_LIMIT: u16 = 100;
/// The most rows a page.
pub const MAX_LIMIT: u16 = 1000;

/// Which page of rows to read: those older than `before`, those newer than
/// `after`, or the newest; at most `limit` of them.
#[derive(Clone, Debug, Default)]
pub struct Page {
    /// A cursor from an earlier page, or blank.
    pub before: String,
    /// A cursor from an earlier page, or blank.
    pub after: String,
    /// 1 to [`MAX_LIMIT`]; `None` or 0 is [`DEFAULT_LIMIT`].
    pub limit: Option<i64>,
}

/// A page's limit and cursor, checked.
#[derive(Clone, Copy, Debug)]
pub(super) struct Checked {
    pub limit: u16,
    pub cursor: Option<Cursor>,
    /// Whether the cursor is `after`: the page is read oldest first.
    pub after: bool,
}

impl Page {
    pub(super) fn check(&self) -> Result<Checked, Error> {
        let limit = match self.limit {
            None | Some(0) => DEFAULT_LIMIT,
            Some(n) => u16::try_from(n)
                .ok()
                .filter(|n| (1..=MAX_LIMIT).contains(n))
                .ok_or_else(|| {
                    Error::request(Code::Page, format!("limit is 1 to {MAX_LIMIT} rows a page"))
                })?,
        };
        let (cursor, after) = match (self.before.is_empty(), self.after.is_empty()) {
            (false, false) => {
                return Err(Error::request(Code::Page, "send before or after, not both"));
            }
            (false, true) => (Some(Cursor::decode("before", &self.before)?), false),
            (true, false) => (Some(Cursor::decode("after", &self.after)?), true),
            (true, true) => (None, false),
        };
        Ok(Checked {
            limit,
            cursor,
            after,
        })
    }
}

/// Filters compiled for a range, a project and a page.
#[derive(Clone, Debug)]
pub struct Plan {
    source: Source,
    /// Every parameter the condition and the cursor use.
    binds: Binds,
    /// The range, scope, filter and search.
    cond: String,
    /// `cond`, and past the cursor.
    paged: String,
    from: i64,
    page: Checked,
}

impl Plan {
    /// Compiles `f` for `from..to` in `project` (or the fleet) and `page`.
    pub fn prepare(
        f: &Filters,
        project: Option<Uuid>,
        from: OffsetDateTime,
        to: OffsetDateTime,
        page: &Page,
    ) -> Result<Self, Error> {
        let page = page.check()?;
        let mut binds = Binds::default();
        let cond = condition(&mut binds, f, project, from, to);
        let mut paged = cond.clone();
        if let Some(cur) = page.cursor {
            // From the cursor's row on, its own timestamp included: the rows
            // sharing it are told apart by their hash, which is worked out
            // only for them (AND and OR don't evaluate what they don't need).
            let ts = binds.int64(cur.ts);
            let hash = binds.uint64(cur.hash);
            let (cmp, bound) = if page.after { (">=", ">") } else { ("<=", "<") };
            paged = format!(
                "{paged}\n  AND ts {cmp} fromUnixTimestamp64Nano({ts})\
                 \n  AND (ts {bound} fromUnixTimestamp64Nano({ts}) OR {} {cmp} {hash})",
                f.source.hash()
            );
        }
        Ok(Self {
            source: f.source,
            binds,
            cond,
            paged,
            from: from.unix_timestamp(),
            page,
        })
    }

    pub(super) fn page(&self) -> Checked {
        self.page
    }

    /// The order the page is read in.
    fn dir(&self) -> &'static str {
        if self.page.after { "ASC" } else { "DESC" }
    }

    /// How many rows a page reads: the limit, one more to tell whether there
    /// are more, and the rows at the cursor that earlier pages returned.
    fn want(&self) -> u32 {
        u32::from(self.page.limit) + 1 + self.page.cursor.map_or(0, |c| u32::from(c.dup))
    }

    /// The query for the timestamp of the last row the page could need, `t`
    /// in Unix nanoseconds, or no row when the range holds fewer. It reads
    /// only timestamps and the filter's columns, so [`Plan::rows_sql`] can
    /// then hash and read whole rows for that stretch alone.
    pub fn cutoff_sql(&self) -> (String, Params) {
        let mut b = self.binds.clone();
        let sql = format!(
            "SELECT toUnixTimestamp64Nano(ts) AS t\nFROM {}\nWHERE {}\nORDER BY ts {}\nLIMIT 1 OFFSET {}",
            self.source.table(),
            self.paged,
            self.dir(),
            b.uint32(self.want() - 1),
        );
        (sql, b.into_params())
    }

    /// The query for the page's rows in the order they are read: newest
    /// first, or after a cursor oldest first. `cutoff` is from
    /// [`Plan::cutoff_sql`], when it found one. Each row has `row_ts`, its
    /// time in Unix nanoseconds, and `row_hash` for its cursor.
    pub fn rows_sql(&self, cutoff: Option<i64>) -> (String, Params) {
        let mut b = self.binds.clone();
        let mut cond = self.paged.clone();
        if let Some(t) = cutoff {
            let cmp = if self.page.after { "<=" } else { ">=" };
            cond = format!(
                "{cond}\n  AND ts {cmp} fromUnixTimestamp64Nano({})",
                b.int64(t)
            );
        }
        let dir = self.dir();
        let sql = format!(
            "SELECT toUnixTimestamp64Nano(ts) AS row_ts, {} AS row_hash, {}\nFROM {}\nWHERE {cond}\
             \nORDER BY row_ts {dir}, row_hash {dir}\nLIMIT {}",
            self.source.hash(),
            self.source.selects(),
            self.source.table(),
            b.uint32(self.want()),
        );
        (sql, b.into_params())
    }

    /// The query that counts every row of the range the query keeps,
    /// whatever the page, in steps of `step` seconds from the range's start,
    /// by level or status class: rows of `b` (the step), `g` (the group)
    /// and `n`.
    pub fn histogram_sql(&self, step: i64) -> (String, Params) {
        let mut b = self.binds.clone();
        let sql = format!(
            "SELECT intDiv(toInt64(toUnixTimestamp(ts)) - {}, {}) AS b, {} AS g, count() AS n\
             \nFROM {}\nWHERE {}\nGROUP BY b, g ORDER BY b, g",
            b.int64(self.from),
            b.int64(step),
            self.source.group(),
            self.source.table(),
            self.cond,
        );
        (sql, b.into_params())
    }
}

/// The condition that keeps `f`'s rows from `from` to `to` in `project`.
fn condition(
    b: &mut Binds,
    f: &Filters,
    project: Option<Uuid>,
    from: OffsetDateTime,
    to: OffsetDateTime,
) -> String {
    let mut parts = vec![
        format!("ts >= fromUnixTimestamp64Nano({})", b.int64(nanos(from))),
        format!("ts < fromUnixTimestamp64Nano({})", b.int64(nanos(to))),
    ];
    let id = |id: Option<Uuid>| id.filter(|id| !id.is_nil());
    if let Some(project) = id(project) {
        parts.push(format!("project_id = {}", b.uuid(project)));
    }
    if let Some(service) = id(f.service) {
        parts.push(format!("service_id = {}", b.uuid(service)));
    }
    if let Some(deployment) = id(f.deployment) {
        parts.push(format!("deployment_id = {}", b.uuid(deployment)));
    }
    let logs = matches!(f.source, Source::Logs | Source::BuildLogs);
    if f.source != Source::BuildLogs {
        if let Some(server) = id(f.server) {
            parts.push(format!("server_id = {}", b.uuid(server)));
        }
        let replica = f.replica.trim();
        if !replica.is_empty() {
            parts.push(format!("startsWith(replica, {})", b.string(replica)));
        }
    }
    if logs && !f.levels.is_empty() {
        let levels: Vec<&str> = f.levels.iter().map(|l| l.as_str()).collect();
        parts.push(format!("has({}, level)", b.strings(&levels)));
    }
    if f.source == Source::Logs
        && let Some(stream) = f.stream
    {
        parts.push(format!("stream = {}", b.string(stream.as_str())));
    }
    if f.source == Source::Http && !f.status.is_empty() {
        let any: Vec<String> = f
            .status
            .iter()
            .map(|c| {
                let lo = b.uint16(c.low());
                let hi = b.uint16(c.low() + 100);
                format!("(status >= {lo} AND status < {hi})")
            })
            .collect();
        parts.push(format!("({})", any.join(" OR ")));
    }
    // Ignoring case, both sides lowered by ClickHouse, in the shape the
    // column's n-gram index serves.
    let search = f.search.trim();
    if !search.is_empty() {
        parts.push(format!(
            "lowerUTF8({}) LIKE concat('%', lowerUTF8({}), '%')",
            f.source.search_col(),
            b.string(&escape_like(search))
        ));
    }
    parts.join("\n  AND ")
}

/// `word` matched as written inside a `LIKE` pattern: its `\`, `%` and `_`
/// escaped with a backslash.
fn escape_like(word: &str) -> String {
    let mut out = String::with_capacity(word.len());
    for c in word.chars() {
        if matches!(c, '\\' | '%' | '_') {
            out.push('\\');
        }
        out.push(c);
    }
    out
}

/// `t` in Unix nanoseconds; ranges are checked to be near now first.
fn nanos(t: OffsetDateTime) -> i64 {
    i64::try_from(t.unix_timestamp_nanos()).unwrap_or(i64::MAX)
}
