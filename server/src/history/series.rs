use std::cmp::Ordering;
use std::collections::{BTreeMap, HashSet};

use serde::Deserialize;

use super::metrics::{Family, Metric, by_name, group};
use super::ranges::{Scope, Window};
use super::{Labeler, OTHER, ParamError, ReadError, deploys, fill_in, retention, shorten_secs};
use crate::api::model::{
    HistoryLine, HistoryPoint, HistoryRange, HistorySeries, HistoryWarning, SeriesBy,
};
use crate::clickhouse::{
    Client, Params, TABLE_CONTAINER_METRICS, TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS,
    TABLE_HOST_METRICS_1M, set,
};
use crate::store::Store;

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

const REQUEST_SERIES: &str = "SELECT t, is_top, g, $outer AS v FROM (
SELECT {from:Int64} + intDiv(toInt64(toUnixTimestamp(ts)) - {from:Int64}, {step:Int64}) * {step:Int64} AS t,
  $is_top AS is_top, if(is_top = 1, $group, '') AS g, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY t, is_top, g, e)
GROUP BY t, is_top, g ORDER BY t";

const TOP_MINUTE_GROUPS: &str = "$group IN (SELECT tg FROM (
SELECT $group AS tg, intDiv(toInt64(toUnixTimestamp(ts)), {sub:Int64}) AS m, $entity AS e, $inner
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY tg, m, e)
GROUP BY tg ORDER BY max(m) DESC, sum(x) DESC, tg LIMIT 10)";

const TOP_REQUEST_GROUPS: &str = "$group IN (SELECT $group FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY $group ORDER BY $rank DESC, $group LIMIT 10)";

const SETTLED: &str = "SELECT min(last) AS w FROM (
SELECT server_id, max(toInt64(toUnixTimestamp(ts))) AS last FROM $table
WHERE ts >= toDateTime({since:Int64}) AND $filter
GROUP BY server_id)";

/// A few of the agents' 10 s ticks, so one late batch holds the newest step back rather than dropping a server.
const REPORTING: i64 = 120;

#[derive(Clone, Debug)]
pub struct SeriesQuery {
    pub scope: Scope,
    pub metrics: Vec<String>,
    pub range: HistoryRange,
    pub by: Option<SeriesBy>,
}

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
            Ok(table) if query.scope.filter(Family::of(table)).is_none() => {
                warnings.push(HistoryWarning::metric_unavailable(
                    metric.name(),
                    format!(
                        "{} is kept per server, not per {}",
                        metric.name(),
                        query.scope.name()
                    ),
                ));
            }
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

#[derive(Deserialize)]
pub(super) struct Cell {
    t: i64,
    is_top: u8,
    g: String,
    pub v: Option<f64>,
}

#[derive(Clone, Copy)]
pub(super) struct Read {
    pub scope: Scope,
    pub metric: Metric,
    pub table: &'static str,
    pub by: Option<SeriesBy>,
}

impl Read {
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
                line.group = Some(group).filter(|g| !g.is_empty());
            }
            lines.push(line);
        }
        Ok(lines)
    }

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

    /// Values sum over servers, so a step still waiting for some is left out rather than drawn as a dip.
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

fn sub_step(table: &str, step: i64) -> i64 {
    if matches!(table, TABLE_HOST_METRICS_1M | TABLE_CONTAINER_METRICS_1M) {
        60
    } else {
        step.min(60)
    }
}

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
