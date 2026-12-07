use time::OffsetDateTime;
use uuid::Uuid;

use super::cursor::Cursor;
use super::sql::Binds;
use crate::api::model::{QueryError, QueryErrorCode, QueryRequest, QuerySource};
use crate::clickhouse::Params;

pub const DEFAULT_LIMIT: u16 = 100;
pub const MAX_LIMIT: u16 = 1000;

#[derive(Clone, Copy, Debug)]
pub(super) struct Checked {
    pub limit: u16,
    pub cursor: Option<Cursor>,
    pub after: bool,
}

fn check(req: &QueryRequest) -> Result<Checked, QueryError> {
    let limit = match req.limit {
        None | Some(0) => DEFAULT_LIMIT,
        Some(n) => u16::try_from(n)
            .ok()
            .filter(|n| (1..=MAX_LIMIT).contains(n))
            .ok_or_else(|| {
                QueryError::new(
                    QueryErrorCode::Page,
                    format!("limit is 1 to {MAX_LIMIT} rows a page"),
                )
            })?,
    };
    let (cursor, after) = match (req.before.is_empty(), req.after.is_empty()) {
        (false, false) => {
            return Err(QueryError::new(
                QueryErrorCode::Page,
                "send before or after, not both",
            ));
        }
        (false, true) => (Some(Cursor::decode("before", &req.before)?), false),
        (true, false) => (Some(Cursor::decode("after", &req.after)?), true),
        (true, true) => (None, false),
    };
    Ok(Checked {
        limit,
        cursor,
        after,
    })
}

#[derive(Clone, Debug)]
pub struct Plan {
    source: QuerySource,
    binds: Binds,
    cond: String,
    paged: String,
    from: i64,
    page: Checked,
}

impl Plan {
    pub fn prepare(
        f: &QueryRequest,
        project: Option<Uuid>,
        from: OffsetDateTime,
        to: OffsetDateTime,
    ) -> Result<Self, QueryError> {
        let page = check(f)?;
        let mut binds = Binds::default();
        let cond = condition(&mut binds, f, project, from, to);
        let mut paged = cond.clone();
        if let Some(cur) = page.cursor {
            // Rows sharing the cursor's timestamp are told apart by hash, computed only for them.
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

    fn dir(&self) -> &'static str {
        if self.page.after { "ASC" } else { "DESC" }
    }

    // The limit, one more to tell if there are more, and the cursor's rows earlier pages returned.
    fn want(&self) -> u32 {
        u32::from(self.page.limit) + 1 + self.page.cursor.map_or(0, |c| u32::from(c.dup))
    }

    // Reads only timestamps and filter columns, so `rows_sql` hashes whole rows for that stretch alone.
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

fn condition(
    b: &mut Binds,
    f: &QueryRequest,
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
    let logs = f.source == QuerySource::Logs;
    if let Some(server) = id(f.server) {
        parts.push(format!("server_id = {}", b.uuid(server)));
    }
    let replica = f.replica.trim();
    if !replica.is_empty() {
        parts.push(format!("startsWith(replica, {})", b.string(replica)));
    }
    if logs && !f.levels.is_empty() {
        let levels: Vec<&str> = f.levels.iter().map(|l| l.as_str()).collect();
        parts.push(format!("has({}, level)", b.strings(&levels)));
    }
    if f.source == QuerySource::Logs
        && let Some(stream) = f.stream
    {
        parts.push(format!("stream = {}", b.string(stream.as_str())));
    }
    if f.source == QuerySource::Http && !f.status.is_empty() {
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
    // Both sides lowered, in the shape the column's n-gram index serves.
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

fn nanos(t: OffsetDateTime) -> i64 {
    i64::try_from(t.unix_timestamp_nanos()).unwrap_or(i64::MAX)
}
