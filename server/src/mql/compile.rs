//! The compiler: a parsed query, a range, a scope and a page into the
//! ClickHouse queries that read them. The condition is written once; the
//! cutoff, rows and histogram reads are made from it.

use std::collections::HashMap;

use time::OffsetDateTime;

use super::cursor::Cursor;
use super::fields::{COL_ATTRIBUTES, COL_PROJECT, Kind, LEVELS, Source};
use super::lexer::Op;
use super::parser::{Cmp, Expr, Query, Target};
use super::quote::quote;
use super::regex;
use super::sql::Binds;
use super::value::{Value, digits};
use super::{Code, Error};
use crate::clickhouse::Params;

/// Rows a page when the request leaves the limit out.
pub const DEFAULT_LIMIT: u16 = 100;
/// The most rows a page.
pub const MAX_LIMIT: u16 = 1000;

/// Whose rows a query reads, and the names its service and server values
/// may use: name to ids, since in the fleet two projects may share a name.
#[derive(Clone, Debug, Default)]
pub struct Scope {
    /// The project, or `None` for the fleet.
    pub project: Option<i64>,
    pub services: HashMap<String, Vec<i64>>,
    pub servers: HashMap<String, Vec<i64>>,
}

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

/// A query compiled for a range, a scope and a page.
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
    /// Compiles `q` for `from..to` in `scope` and `page`.
    pub fn prepare(
        q: &Query,
        scope: &Scope,
        from: OffsetDateTime,
        to: OffsetDateTime,
        page: &Page,
    ) -> Result<Self, Error> {
        let page = page.check()?;
        let mut binds = Binds::default();
        let cond = condition(&mut binds, q, scope, from, to)?;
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
                q.source.hash()
            );
        }
        Ok(Self {
            source: q.source,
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

/// The condition that keeps `q`'s rows from `from` to `to` in `scope`.
fn condition(
    b: &mut Binds,
    q: &Query,
    scope: &Scope,
    from: OffsetDateTime,
    to: OffsetDateTime,
) -> Result<String, Error> {
    let mut parts = vec![
        format!("ts >= fromUnixTimestamp64Nano({})", b.int64(nanos(from))),
        format!("ts < fromUnixTimestamp64Nano({})", b.int64(nanos(to))),
    ];
    if let Some(project) = scope.project.and_then(|id| u64::try_from(id).ok()) {
        parts.push(format!("{COL_PROJECT} = {}", b.uint64(project)));
    }
    if let Some(filter) = &q.filter {
        // In parentheses, so an OR can't reach past the scope and range.
        parts.push(format!("({})", expr(b, scope, filter)?));
    }
    // Ignoring case, both sides lowered by ClickHouse, in the shape the
    // column's n-gram index serves: words of three characters or more skip
    // the granules that can't hold them.
    for word in &q.words {
        parts.push(format!(
            "lowerUTF8({}) LIKE concat('%', lowerUTF8({}), '%')",
            q.source.search_col(),
            b.string(&escape_like(word))
        ));
    }
    Ok(parts.join("\n  AND "))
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

fn expr(b: &mut Binds, scope: &Scope, e: &Expr) -> Result<String, Error> {
    match e {
        Expr::And(terms) => join(b, scope, terms, " AND "),
        Expr::Or(terms) => join(b, scope, terms, " OR "),
        Expr::Not(inner) => Ok(format!("NOT ({})", expr(b, scope, inner)?)),
        Expr::Cmp(c) => cmp(b, scope, c),
    }
}

fn join(b: &mut Binds, scope: &Scope, terms: &[Expr], sep: &str) -> Result<String, Error> {
    let parts = terms
        .iter()
        .map(|t| expr(b, scope, t).map(|sql| format!("({sql})")))
        .collect::<Result<Vec<_>, _>>()?;
    Ok(parts.join(sep))
}

/// One comparison. The column comes from the field table and the operator
/// from the parsed [`Op`]; the value is always a parameter.
fn cmp(b: &mut Binds, scope: &Scope, c: &Cmp) -> Result<String, Error> {
    let col = match &c.target {
        Target::Field(f) => f.col.to_owned(),
        Target::Attr(name) => format!("{COL_ATTRIBUTES}[{}]", b.string(name)),
    };
    let kind = c.target.kind();
    let op = c.op.as_str();
    let negate = |sql: String| {
        if c.op.is_negated() {
            format!("NOT {sql}")
        } else {
            sql
        }
    };
    Ok(match (kind, &c.value) {
        (Kind::Service | Kind::Server, _) => {
            let ids = resolve(kind, scope, c)?;
            negate(format!("has({}, {col})", b.ids(&ids)))
        }
        (_, Value::Regex(re)) => negate(format!("match({col}, {})", b.string(re))),
        (Kind::Replica, Value::Text(prefix)) => {
            negate(format!("startsWith({col}, {})", b.string(prefix)))
        }
        (Kind::Level, Value::Text(level)) if c.op.is_ordering() => {
            let keep = levels(c.op, level);
            format!("has({}, {col})", b.strings(&keep))
        }
        (_, Value::Id(n) | Value::Micros(n)) => format!("{col} {op} {}", b.uint64(*n)),
        (_, Value::StatusClass(class)) => {
            let (lo, hi) = (class * 100, (class + 1) * 100);
            match c.op {
                Op::Gt => format!("{col} >= {}", b.uint16(hi)),
                Op::Ge => format!("{col} >= {}", b.uint16(lo)),
                Op::Lt => format!("{col} < {}", b.uint16(lo)),
                Op::Le => format!("{col} < {}", b.uint16(hi)),
                _ => {
                    let (lo, hi) = (b.uint16(lo), b.uint16(hi));
                    negate(format!("({col} >= {lo} AND {col} < {hi})"))
                }
            }
        }
        (_, Value::Status(n)) => format!("{col} {op} {}", b.uint16(*n)),
        (_, Value::Number(n)) => format!("toFloat64OrNull({col}) {op} {}", b.float64(*n)),
        (_, Value::Text(v)) => format!("{col} {op} {}", b.string(v)),
    })
}

/// The levels `op level` keeps, least severe first.
fn levels(op: Op, level: &str) -> Vec<&'static str> {
    let r = LEVELS.iter().position(|l| *l == level).unwrap_or(0);
    LEVELS
        .iter()
        .enumerate()
        .filter(|&(i, _)| match op {
            Op::Gt => i > r,
            Op::Ge => i >= r,
            Op::Lt => i < r,
            Op::Le => i <= r,
            _ => false,
        })
        .map(|(_, l)| *l)
        .collect()
}

/// The ids a service or server value means: the names in scope it matches
/// (all that match, for a regular expression), else an id.
fn resolve(kind: Kind, scope: &Scope, c: &Cmp) -> Result<Vec<u64>, Error> {
    let (names, what) = if kind == Kind::Server {
        (&scope.servers, "server")
    } else {
        (&scope.services, "service")
    };
    let mut ids: Vec<u64> = if c.op.is_regex() {
        let re = name_matcher(&c.raw).map_err(|err| {
            Error::at(
                Code::BadValue,
                c.value_pos,
                format!("{} isn't a regular expression: {err}", quote(&c.raw)),
            )
        })?;
        names
            .iter()
            .filter(|(name, _)| re.is_match(name))
            .flat_map(|(_, list)| list)
            .filter_map(|&id| u64::try_from(id).ok())
            .collect()
    } else if let Some(list) = names.get(&c.raw) {
        list.iter()
            .filter_map(|&id| u64::try_from(id).ok())
            .collect()
    } else if let Some(id) = digits(&c.raw).filter(|&id| i64::try_from(id).is_ok()) {
        vec![id]
    } else {
        let place = if kind == Kind::Service && scope.project.is_some() {
            " in this project"
        } else {
            ""
        };
        return Err(Error::at(
            Code::BadValue,
            c.value_pos,
            format!("there's no {what} named {}{place}", quote(&c.raw)),
        ));
    };
    ids.sort_unstable();
    ids.dedup();
    Ok(ids)
}

/// The matcher for names `pattern`, an RE2 pattern the parser checked,
/// matches. The `regex` crate can still refuse one RE2 reads, such as a
/// script newer than its Unicode tables; it says why in its last line.
fn name_matcher(pattern: &str) -> Result<::regex::Regex, String> {
    let rust = regex::translate(pattern).map_err(|err| err.to_string())?;
    ::regex::RegexBuilder::new(&rust)
        .nest_limit(2 * regex::MAX_HEIGHT)
        .build()
        .map_err(|err| {
            let text = err.to_string();
            let last = text.lines().last().unwrap_or_default();
            last.strip_prefix("error: ").unwrap_or(last).to_owned()
        })
}
