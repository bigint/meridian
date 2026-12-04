//! Series: metrics of a scope in steps over a range, one line a metric, or
//! a line a group (the busiest ten, then the rest as "other").

use std::cmp::Ordering;
use std::collections::{BTreeMap, HashSet};

use serde::Deserialize;

use super::metrics::{Family, Metric, by_name, group};
use super::ranges::{Scope, Window};
use super::{Labeler, OTHER, ParamError, ReadError, deploys, retention, shorten_secs};
use crate::api::model::{HistoryLine, HistoryPoint, HistoryRange, HistorySeries, SeriesBy};
use crate::clickhouse::{
    Client, Params, TABLE_CONTAINER_METRICS, TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS,
    TABLE_HOST_METRICS_1M, set,
};
use crate::store::Store;

/// One host or container metric in steps: each entity's aggregate in a
/// minute (or the step, when shorter), the entities combined per minute,
/// then the minutes averaged over the step.
const MINUTE_SERIES: &str = "SELECT t, is_top, g, avg(v1) AS v FROM (
SELECT t, is_top, g, m, $outer AS v1 FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m,
  $is_top AS is_top, if(is_top = 1, $group, '') AS g, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY t, m, is_top, g, e)
GROUP BY t, is_top, g, m)
GROUP BY t, is_top, g ORDER BY t";

/// One request metric in steps, straight from the requests (or their
/// minutes) in each step.
const REQUEST_SERIES: &str = "SELECT t, is_top, g, $outer AS v FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  $is_top AS is_top, if(is_top = 1, $group, '') AS g, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY t, is_top, g, e)
GROUP BY t, is_top, g ORDER BY t";

/// True for the ten host or container groups with the highest total over
/// the range: the sum of each entity's minutes.
const TOP_MINUTE_GROUPS: &str = "$group IN (SELECT tg FROM (
SELECT $group AS tg, intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY tg, m, e)
GROUP BY tg ORDER BY sum(x) DESC LIMIT 10)";

/// True for the ten request groups ranked first over the range.
const TOP_REQUEST_GROUPS: &str = "$group IN (SELECT $group FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY $group ORDER BY $rank DESC LIMIT 10)";

/// Of the servers that sent rows in the last minutes, the oldest newest row:
/// every reporting server has sent its rows up to then.
const SETTLED: &str = "SELECT min(last) AS w FROM (
SELECT server_id, max(toInt64(toUnixTimestamp(ts))) AS last FROM $table
WHERE ts >= toDateTime({since:Int64}) AND $filter
GROUP BY server_id)";

/// How recently a server must have sent host or container rows to count as
/// reporting: a few of the agents' 10 s ticks, so one late batch holds the
/// newest step back rather than dropping the server from it.
const REPORTING: i64 = 120;

/// What a chart asks for.
#[derive(Clone, Debug)]
pub struct SeriesQuery {
    pub scope: Scope,
    /// The metrics by name, as the comma list gave them.
    pub metrics: Vec<String>,
    pub range: HistoryRange,
    pub by: Option<SeriesBy>,
}

/// Reads `query`'s metrics, the deploys in the range, and what couldn't be
/// done as asked.
pub async fn series(
    clickhouse: &Client,
    store: &Store,
    query: SeriesQuery,
) -> Result<HistorySeries, ReadError> {
    if query.metrics.is_empty() {
        return Err(ParamError::new("metrics is required").into());
    }
    let mut metrics = Vec::with_capacity(query.metrics.len());
    for name in &query.metrics {
        let metric = Metric::parse(name)
            .ok_or_else(|| ParamError::new(format!("unknown metric {name:?}")))?;
        metrics.push(metric);
    }
    let now = time::OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(query.range, now);
    let mut warnings = Vec::new();
    let mut plans = Vec::new();
    let mut seen = HashSet::new();
    for metric in metrics {
        if !seen.insert(metric) {
            continue;
        }
        match metric.table(query.scope, query.by, window.rollup) {
            Err(warning) => warnings.push(warning),
            Ok(table) if query.scope.filter(Family::of(table)).is_none() => warnings.push(format!(
                "W_METRIC_UNAVAILABLE: {} is kept per server, not per {}",
                metric.name(),
                query.scope.name()
            )),
            Ok(table) => plans.push((metric, table)),
        }
    }
    let tables: Vec<&str> = plans.iter().map(|(_, table)| *table).collect();
    let retention = retention(store).await?;
    let (from, shortened) = shorten_secs(&tables, window.from, now, window.step, retention);
    warnings.extend(shortened);
    let window = Window { from, ..window };

    let mut names = Labeler::new(store.clone());
    let mut series = Vec::new();
    for (metric, table) in plans {
        let read = Read {
            scope: query.scope,
            metric,
            table,
            by: query.by,
        };
        series.extend(read.lines(clickhouse, &mut names, window, now).await?);
    }
    let deploys = deploys::deploys(store, query.scope, window.from, window.to).await?;
    Ok(HistorySeries {
        from: window.from,
        to: window.to,
        step: window.step,
        series,
        deploys,
        warnings,
    })
}

/// One row of the series SQL: a step's start, whether its group is in the
/// top ten, the group, and the value.
#[derive(Deserialize)]
pub(super) struct Cell {
    t: i64,
    is_top: u8,
    g: String,
    pub v: Option<f64>,
}

/// One metric of a scope, read from one table, grouped or not.
#[derive(Clone, Copy)]
pub(super) struct Read {
    pub scope: Scope,
    pub metric: Metric,
    pub table: &'static str,
    pub by: Option<SeriesBy>,
}

impl Read {
    /// The metric's lines over `window`: one without `by`, else one a group,
    /// the busiest first and the rest as "other" last. Every step of the
    /// range has a point. A rate's last step, still running at `now`, is
    /// over the time it has run.
    pub async fn lines(
        self,
        clickhouse: &Client,
        names: &mut Labeler,
        window: Window,
        now: i64,
    ) -> Result<Vec<HistoryLine>, ReadError> {
        let cells = self.cells(clickhouse, window).await?;
        let mut values: BTreeMap<(bool, String), BTreeMap<i64, Option<f64>>> = BTreeMap::new();
        let mut totals: BTreeMap<(bool, String), f64> = BTreeMap::new();
        for cell in cells {
            let key = (cell.is_top == 1, cell.g);
            let mut v = cell.v;
            if self.metric.rate() {
                v = v.map(|v| partial(v, cell.t, now, window.step));
            }
            *totals.entry(key.clone()).or_default() += v.unwrap_or(0.0);
            values.entry(key).or_default().insert(cell.t, v);
        }
        if self.by.is_none() && values.is_empty() {
            values.insert((true, String::new()), BTreeMap::new());
        }
        let mut keys: Vec<(bool, String)> = values.keys().cloned().collect();
        keys.sort_by(|a, b| {
            b.0.cmp(&a.0)
                .then_with(|| {
                    let total = |k| totals.get(k).copied().unwrap_or(0.0);
                    total(b).partial_cmp(&total(a)).unwrap_or(Ordering::Equal)
                })
                .then_with(|| a.1.cmp(&b.1))
        });
        let name = self.metric.name();
        let mut lines = Vec::with_capacity(keys.len());
        for key in keys {
            let mut line = HistoryLine {
                key: name.to_owned(),
                metric: name.to_owned(),
                group: None,
                label: self.metric.label().to_owned(),
                unit: self.metric.unit(),
                points: fill(values.get(&key), window, self.metric.counter()),
            };
            if let Some(by) = self.by {
                let group = if key.0 { key.1 } else { OTHER.to_owned() };
                line.key = format!("{name}:{group}");
                line.label = names.label(by_name(by), &group).await?;
                // A blank group, such as requests with no country, is null.
                line.group = Some(group).filter(|g| !g.is_empty());
            }
            lines.push(line);
        }
        Ok(lines)
    }

    /// Runs the series SQL over `window`. Host and container rows stop
    /// where [`Read::settled`] says.
    pub async fn cells(self, clickhouse: &Client, window: Window) -> Result<Vec<Cell>, ReadError> {
        let Some(agg) = self.metric.agg(self.table) else {
            return Ok(Vec::new());
        };
        let family = Family::of(self.table);
        let filter = self.scope.filter(family).unwrap_or("1");
        let group_expr = self.by.and_then(|by| group(self.table, by));
        let entity = family.entity();
        let template = if family == Family::Http {
            REQUEST_SERIES
        } else {
            MINUTE_SERIES
        };
        let top_template = if family == Family::Http {
            TOP_REQUEST_GROUPS
        } else {
            TOP_MINUTE_GROUPS
        };
        let shared = [
            ("table", self.table),
            ("filter", filter),
            ("entity", entity),
            ("inner", agg.inner.as_str()),
            ("rank", agg.rank),
        ];
        let is_top = group_expr.map_or_else(
            || "1".to_owned(),
            |g| fill_in(top_template, &[&shared[..], &[("group", g)]].concat()),
        );
        let sql = fill_in(
            template,
            &[
                &shared[..],
                &[
                    ("outer", agg.outer),
                    ("is_top", is_top.as_str()),
                    ("group", group_expr.unwrap_or("''")),
                ],
            ]
            .concat(),
        );
        let mut to = window.to;
        let now = time::OffsetDateTime::now_utc().unix_timestamp();
        if family != Family::Http
            && to > now - REPORTING
            && let Some(cut) = self.settled(clickhouse, window.step, now).await?
        {
            to = to.min(cut);
        }
        let mut params = Params::new();
        set(&mut params, "from", window.from);
        set(&mut params, "to", to);
        set(&mut params, "step", window.step);
        set(&mut params, "sub", sub_step(self.table, window.step));
        self.scope.bind(&mut params);
        Ok(clickhouse.query(&sql, &params).await?)
    }

    /// Where a host or container series stops: the end of the newest
    /// sub-step every reporting server has sent rows in. Values are summed
    /// over servers, so a sub-step still waiting for some would read low
    /// (and a fleet's memory total count only the servers in it); it and
    /// every step after are left out, missing, rather than drawn as a dip.
    /// `None` when no server reported lately.
    async fn settled(
        self,
        clickhouse: &Client,
        step: i64,
        now: i64,
    ) -> Result<Option<i64>, ReadError> {
        #[derive(Deserialize)]
        struct Newest {
            w: i64,
        }
        let raw = match self.table {
            TABLE_HOST_METRICS | TABLE_HOST_METRICS_1M => TABLE_HOST_METRICS,
            _ => TABLE_CONTAINER_METRICS,
        };
        let filter = self.scope.filter(Family::of(raw)).unwrap_or("1");
        let sql = fill_in(SETTLED, &[("table", raw), ("filter", filter)]);
        let mut params = Params::new();
        set(&mut params, "since", now - REPORTING);
        self.scope.bind(&mut params);
        let rows: Vec<Newest> = clickhouse.query(&sql, &params).await?;
        let sub = sub_step(self.table, step);
        Ok(rows
            .first()
            .filter(|row| row.w > 0)
            .map(|row| (row.w / sub + 1) * sub))
    }
}

/// The seconds host and container values are combined over before they are
/// averaged over a step: a minute, or the step when shorter. The `_1m`
/// tables hold minutes already.
fn sub_step(table: &str, step: i64) -> i64 {
    if matches!(table, TABLE_HOST_METRICS_1M | TABLE_CONTAINER_METRICS_1M) {
        60
    } else {
        step.min(60)
    }
}

/// A per-minute rate of the step starting at `t`, over the time the step
/// has run when it is still running at `now` (at least a second).
#[allow(
    clippy::cast_precision_loss,
    reason = "seconds within a step are far below 2^52"
)]
fn partial(v: f64, t: i64, now: i64, step: i64) -> f64 {
    let ran = now - t;
    if ran < step {
        v * step as f64 / ran.max(1) as f64
    } else {
        v
    }
}

/// A point for every step of `window`, zero or missing where nothing was
/// read.
fn fill(
    values: Option<&BTreeMap<i64, Option<f64>>>,
    window: Window,
    counter: bool,
) -> Vec<HistoryPoint> {
    let step = usize::try_from(window.step).unwrap_or(1).max(1);
    (window.from..window.to)
        .step_by(step)
        .map(|t| {
            let v = values.and_then(|values| values.get(&t).copied().flatten());
            HistoryPoint(t, if counter { v.or(Some(0.0)) } else { v })
        })
        .collect()
}

/// `template` with each `$name` replaced by its value, in one pass, so a
/// value is never read as a template.
fn fill_in(template: &str, values: &[(&str, &str)]) -> String {
    let mut out = String::with_capacity(template.len() * 2);
    let mut rest = template;
    while let Some(at) = rest.find('$') {
        out.push_str(&rest[..at]);
        let after = &rest[at + 1..];
        let len = after
            .find(|c: char| !(c.is_ascii_lowercase() || c == '_'))
            .unwrap_or(after.len());
        let name = &after[..len];
        if let Some((_, value)) = values.iter().find(|(n, _)| *n == name) {
            out.push_str(value);
        } else {
            out.push('$');
            out.push_str(name);
        }
        rest = &after[len..];
    }
    out.push_str(rest);
    out
}
