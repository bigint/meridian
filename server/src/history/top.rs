use serde::Deserialize;

use super::metrics::Family;
use super::ranges::{Scope, Window};
use super::{Labeler, ParamError, ReadError, fill_in, retention, shorten_secs};
use crate::api::model::{HistoryRange, HistoryTop, HistoryTopRow, TopBy};
use crate::clickhouse::{Client, Params, TABLE_HTTP, TABLE_HTTP_1M, TABLE_HTTP_SPLIT_1M, set};
use crate::store::Store;

pub const MAX_TOP: i64 = 50;

const TOP: &str = "SELECT $key AS key, toInt64($count) AS requests, $latency AS p95
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY key ORDER BY requests DESC, key LIMIT {limit:UInt32}";

pub async fn top(
    clickhouse: &Client,
    store: &Store,
    scope: Scope,
    range: HistoryRange,
    by: TopBy,
    limit: Option<i64>,
) -> Result<HistoryTop, ReadError> {
    #[derive(clickhouse::Row, Deserialize)]
    struct Row {
        key: String,
        requests: i64,
        p95: Option<f64>,
    }
    let limit = match limit.unwrap_or(0) {
        0 => 10,
        n if (1..=MAX_TOP).contains(&n) => n,
        _ => return Err(ParamError::new(format!("limit must be 1–{MAX_TOP}")).into()),
    };
    let now = time::OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(range, now);
    // Only the status list shows a p95. Longer ranges read the rollups.
    let none = "CAST(NULL AS Nullable(Float64))";
    let (table, key, count, latency) = match (by, window.rollup) {
        (TopBy::Service, false) => (TABLE_HTTP, "toString(service_id)", "count()", none),
        (TopBy::Service, true) => (TABLE_HTTP_1M, "toString(service_id)", "sum(requests)", none),
        (TopBy::Country, false) => (TABLE_HTTP, "country", "count()", none),
        (TopBy::Country, true) => (TABLE_HTTP_SPLIT_1M, "country", "sum(requests)", none),
        (TopBy::Status, false) => (
            TABLE_HTTP,
            "toString(status)",
            "count()",
            "toNullable(quantile(0.95)(duration_us) / 1000)",
        ),
        (TopBy::Status, true) => (
            TABLE_HTTP_SPLIT_1M,
            "toString(status)",
            "sum(requests)",
            "toNullable(quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000)",
        ),
    };
    let retention = retention(store).await?;
    let (from, warnings) = shorten_secs(&[table], window.from, now, window.step, retention);
    let filter = scope.filter(Family::Http).unwrap_or("1");
    let sql = fill_in(
        TOP,
        &[
            ("key", key),
            ("count", count),
            ("latency", latency),
            ("table", table),
            ("filter", filter),
        ],
    );
    let mut params = Params::new();
    set(&mut params, "from", from);
    set(&mut params, "to", window.to);
    set(&mut params, "limit", limit);
    scope.bind(&mut params);
    let rows: Vec<Row> = clickhouse.query(&sql, &params).await?;
    let mut names = Labeler::new(store.clone());
    let mut out = Vec::with_capacity(rows.len());
    for r in rows {
        let label = match by {
            TopBy::Service => Some(names.label("service", &r.key).await?),
            _ => None,
        };
        out.push(HistoryTopRow {
            key: r.key,
            label,
            requests: r.requests,
            p95: r.p95,
        });
    }
    Ok(HistoryTop {
        rows: out,
        warnings,
    })
}
