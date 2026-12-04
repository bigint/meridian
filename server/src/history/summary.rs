//! The summary: a scope's headline tiles over a range, each with the same
//! figure over the range before and a sparkline.

use super::metrics::Metric;
use super::ranges::{Scope, Window};
use super::series::Read;
use super::{Labeler, ReadError, kept_days, retention, shorten_secs};
use crate::api::model::{HistoryRange, HistorySummary, HistoryTile, TileKey};
use crate::clickhouse::Client;
use crate::store::Store;

/// How many points a tile's sparkline has.
const SPARK_POINTS: i64 = 30;

/// The tiles, in order, and the metric each reads. Requests and egress are
/// totals; the error rate, p95, CPU and memory are over the whole range.
const TILES: [(TileKey, Metric); 6] = [
    (TileKey::Requests, Metric::RequestsCount),
    (TileKey::ErrorRate, Metric::ErrorRate),
    (TileKey::P95, Metric::P95),
    (TileKey::Cpu, Metric::Cpu),
    (TileKey::Memory, Metric::Memory),
    (TileKey::Egress, Metric::Egress),
];

/// Reads a scope's tiles over `range`.
pub async fn summary(
    clickhouse: &Client,
    store: &Store,
    scope: Scope,
    range: HistoryRange,
) -> Result<HistorySummary, ReadError> {
    let now = time::OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(range, now);
    let span = window.to - window.from;
    let spark = span / SPARK_POINTS;
    let retention = retention(store).await?;
    let mut names = Labeler::new(store.clone());
    let mut tiles = Vec::with_capacity(TILES.len());
    let mut warnings: Vec<String> = Vec::new();
    for (key, metric) in TILES {
        // Every tile's metric has a table for every scope ungrouped.
        let Ok(table) = metric.table(scope, None, window.rollup) else {
            continue;
        };
        let read = Read {
            scope,
            metric,
            table,
            by: None,
        };
        let (start, shortened) = shorten_secs(&[table], window.from, now, spark, retention);
        for warning in shortened {
            if !warnings.contains(&warning) {
                warnings.push(warning);
            }
        }
        let value = single(clickhouse, read, start, window.to, true).await?;
        // The range before only when the table still keeps all of it: a
        // part of it would make a false change.
        let kept = now - kept_days(table, retention) * 86_400;
        let previous = if window.from - span >= kept {
            single(clickhouse, read, window.from - span, window.from, false).await?
        } else {
            None
        };
        let spark_window = Window {
            step: spark,
            ..window
        };
        let spark = read
            .lines(clickhouse, &mut names, spark_window, now)
            .await?
            .into_iter()
            .next()
            .map_or_else(Vec::new, |line| line.points);
        tiles.push(HistoryTile {
            key,
            value,
            previous,
            unit: metric.unit(),
            spark,
        });
    }
    Ok(HistorySummary {
        from: window.from,
        to: window.to,
        tiles,
        warnings,
    })
}

/// A metric over `[from, to)` as one figure: one step the whole range, so
/// host and container values are averaged over the minutes and a replica
/// replaced in the range counts once. With no rows at all a counter is 0
/// when `zero` says so, else `None`: the range before, with nothing kept,
/// has no figure to compare with.
async fn single(
    clickhouse: &Client,
    read: Read,
    from: i64,
    to: i64,
    zero: bool,
) -> Result<Option<f64>, ReadError> {
    if from >= to {
        return Ok(None);
    }
    let window = Window {
        from,
        to,
        step: to - from,
        rollup: false,
    };
    let cells = read.cells(clickhouse, window).await?;
    Ok(match cells.into_iter().next() {
        Some(cell) => cell.v,
        None if zero && read.metric.counter() => Some(0.0),
        None => None,
    })
}
