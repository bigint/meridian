use futures_util::future::try_join_all;

use super::metrics::Metric;
use super::ranges::{Scope, Window};
use super::series::Read;
use super::{Labeler, ReadError, kept_days, retention, shorten_secs};
use crate::api::model::{
    HistoryRange, HistorySummary, HistoryTile, HistoryUnit, HistoryWarning, TileKey,
};
use crate::clickhouse::{Client, Retention};
use crate::store::Store;

const SPARK_POINTS: i64 = 30;

const TILES: [(TileKey, Metric); 6] = [
    (TileKey::Requests, Metric::RequestsCount),
    (TileKey::ErrorRate, Metric::ErrorRate),
    (TileKey::P95, Metric::P95),
    (TileKey::Cpu, Metric::Cpu),
    (TileKey::Memory, Metric::Memory),
    (TileKey::Egress, Metric::Egress),
];

fn unit(key: TileKey) -> HistoryUnit {
    match key {
        TileKey::Requests => HistoryUnit::Count,
        TileKey::ErrorRate => HistoryUnit::Percent,
        TileKey::P95 => HistoryUnit::Milliseconds,
        TileKey::Cpu => HistoryUnit::Cores,
        TileKey::Memory | TileKey::Egress => HistoryUnit::Bytes,
    }
}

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
    // Only when the table keeps all of it: a part would show a false change.
    let kept = now - kept_days(read.table, retention) * 86_400;
    let previous = if window.from - span >= kept {
        single(clickhouse, read, window.from - span, window.from, false).await?
    } else {
        None
    };
    // Only a deployment's tiles draw a sparkline; other scopes get none.
    let spark = if matches!(read.scope, Scope::Deployment(_)) {
        let spark_window = Window {
            from: start,
            step: spark,
            ..window
        };
        // An ungrouped line has no group to name, so the labeler reads nothing.
        let mut names = Labeler::new(store.clone());
        read.lines(clickhouse, &mut names, spark_window, now)
            .await?
            .into_iter()
            .next()
            .map_or_else(Vec::new, |line| line.points)
    } else {
        Vec::new()
    };
    let tile = HistoryTile {
        key,
        value,
        previous,
        unit: unit(key),
        spark,
    };
    Ok((tile, shortened))
}

/// With no rows, a counter is 0 only when `zero` says so: a range before with nothing kept has no figure.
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
