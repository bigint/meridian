use futures_util::future::try_join_all;

use super::metrics::Metric;
use super::ranges::{Scope, Window, whole_minutes};
use super::series::Read;
use super::{ReadError, kept_days, retention, shorten_secs};
use crate::api::model::{
    HistoryRange, HistorySummary, HistoryTile, HistoryUnit, HistoryWarning, TileKey,
};
use crate::clickhouse::{Client, Retention};
use crate::store::Store;

// A shortened range starts on a whole 30th of it.
const STEPS: i64 = 30;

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
        // Every tile's metric has a rollup for every scope ungrouped; a tile is one figure, so minutes are fine enough.
        let table = metric.table(scope, None, true).ok()?;
        let read = Read {
            scope,
            metric,
            table,
            by: None,
        };
        Some(tile(clickhouse, key, read, window, now, retention))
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
    key: TileKey,
    read: Read,
    window: Window,
    now: i64,
    retention: Retention,
) -> Result<(HistoryTile, Vec<HistoryWarning>), ReadError> {
    let span = window.to - window.from;
    let (start, shortened) = shorten_secs(&[read.table], window.from, now, span / STEPS, retention);
    let value = single(clickhouse, read, start, window.to, true).await?;
    // Only when the table keeps all of it: a part would show a false change.
    let kept = now - kept_days(read.table, retention) * 86_400;
    let previous = if window.from - span >= kept {
        single(clickhouse, read, window.from - span, window.from, false).await?
    } else {
        None
    };
    let tile = HistoryTile {
        key,
        value,
        previous,
        unit: unit(key),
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
    let (from, to) = whole_minutes(from, to);
    let window = Window {
        from,
        to,
        step: to - from,
        rollup: true,
    };
    let cells = read.cells(clickhouse, window).await?;
    Ok(match cells.into_iter().next() {
        Some(cell) => cell.v,
        None if zero && read.metric.counter() => Some(0.0),
        None => None,
    })
}
