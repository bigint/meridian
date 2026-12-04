//! The summary: a scope's headline tiles over a range, each with the same
//! figure over the range before and a sparkline. The tiles are read at once,
//! each its three reads in turn.

use futures_util::future::try_join_all;

use super::metrics::Metric;
use super::ranges::{Scope, Window};
use super::series::Read;
use super::{Labeler, ReadError, kept_days, retention, shorten_secs};
use crate::api::model::{HistoryRange, HistorySummary, HistoryTile, HistoryWarning, TileKey};
use crate::clickhouse::{Client, Retention};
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

/// Reads a scope's tiles over `range`, the tiles at once.
pub async fn summary(
    clickhouse: &Client,
    store: &Store,
    scope: Scope,
    range: HistoryRange,
) -> Result<HistorySummary, ReadError> {
    let now = time::OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(range, now);
    let retention = retention(store).await?;
    let reads = TILES.into_iter().filter_map(|(key, metric)| {
        // Every tile's metric has a table for every scope ungrouped.
        let table = metric.table(scope, None, window.rollup).ok()?;
        let read = Read {
            scope,
            metric,
            table,
            by: None,
        };
        Some(tile(clickhouse, store, key, read, window, now, retention))
    });
    let mut tiles = Vec::with_capacity(TILES.len());
    let mut warnings: Vec<HistoryWarning> = Vec::new();
    for (tile, shortened) in try_join_all(reads).await? {
        tiles.push(tile);
        for warning in shortened {
            if !warnings.contains(&warning) {
                warnings.push(warning);
            }
        }
    }
    Ok(HistorySummary {
        from: window.from,
        to: window.to,
        tiles,
        warnings,
    })
}

/// One tile: its figure over the range, as far as its table keeps it, the
/// figure over the range before, and its sparkline over the same part of the
/// range as the figure. Gives what was shortened, too.
async fn tile(
    clickhouse: &Client,
    store: &Store,
    key: TileKey,
    read: Read,
    window: Window,
    now: i64,
    retention: Retention,
) -> Result<(HistoryTile, Vec<HistoryWarning>), ReadError> {
    let span = window.to - window.from;
    let spark = span / SPARK_POINTS;
    let (start, shortened) = shorten_secs(&[read.table], window.from, now, spark, retention);
    let value = single(clickhouse, read, start, window.to, true).await?;
    // The range before only when the table still keeps all of it: a part
    // of it would make a false change.
    let kept = now - kept_days(read.table, retention) * 86_400;
    let previous = if window.from - span >= kept {
        single(clickhouse, read, window.from - span, window.from, false).await?
    } else {
        None
    };
    let spark_window = Window {
        from: start,
        step: spark,
        ..window
    };
    // An ungrouped line has no group to name, so the labeler reads nothing.
    let mut names = Labeler::new(store.clone());
    let spark = read
        .lines(clickhouse, &mut names, spark_window, now)
        .await?
        .into_iter()
        .next()
        .map_or_else(Vec::new, |line| line.points);
    let tile = HistoryTile {
        key,
        value,
        previous,
        unit: read.metric.unit(),
        spark,
    };
    Ok((tile, shortened))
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
