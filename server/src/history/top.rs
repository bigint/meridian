//! Top lists: a scope's busiest services, countries, statuses or clients over a
//! range, from the stored requests.

use serde::Deserialize;

use super::metrics::Family;
use super::ranges::{Scope, Window};
use super::{Labeler, ParamError, ReadError, fill_in, retention, shorten_secs};
use crate::api::model::{HistoryRange, HistoryTop, HistoryTopRow, TopBy};
use crate::clickhouse::{Client, Params, TABLE_HTTP, set};
use crate::store::Store;

/// The most rows a top list has.
pub const MAX_TOP: i64 = 50;

/// The groups ranked by requests.
const TOP: &str = "SELECT $key AS key, count() AS requests, countIf(status >= 500) AS errors,
  quantile(0.95)(duration_us) / 1000 AS p95, sum(tx_bytes) AS bytes
FROM $table
WHERE ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64}) AND $filter
GROUP BY key ORDER BY requests DESC, key LIMIT {limit:UInt32}";

/// Reads a scope's busiest groups by `by`, `limit` of them (10 when left
/// out).
pub async fn top(
    clickhouse: &Client,
    store: &Store,
    scope: Scope,
    range: HistoryRange,
    by: TopBy,
    limit: Option<i64>,
) -> Result<HistoryTop, ReadError> {
    #[derive(Deserialize)]
    struct Row {
        key: String,
        requests: i64,
        errors: i64,
        p95: Option<f64>,
        bytes: i64,
    }
    let limit = match limit.unwrap_or(0) {
        0 => 10,
        n if (1..=MAX_TOP).contains(&n) => n,
        _ => return Err(ParamError::new(format!("limit must be 1–{MAX_TOP}")).into()),
    };
    let key = match by {
        TopBy::Service => "toString(service_id)",
        TopBy::Country => "country",
        TopBy::Status => "toString(status)",
        TopBy::ClientIp => "client_ip",
    };
    let now = time::OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(range, now);
    let retention = retention(store).await?;
    let (from, warnings) = shorten_secs(&[TABLE_HTTP], window.from, now, window.step, retention);
    let filter = scope.filter(Family::Http).unwrap_or("1");
    let sql = fill_in(
        TOP,
        &[("key", key), ("table", TABLE_HTTP), ("filter", filter)],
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
            TopBy::Service => names.label("service", &r.key).await?,
            _ => r.key.clone(),
        };
        out.push(HistoryTopRow {
            key: r.key,
            label,
            requests: r.requests,
            errors: r.errors,
            p95: r.p95,
            bytes: r.bytes,
        });
    }
    Ok(HistoryTop {
        rows: out,
        warnings,
    })
}
