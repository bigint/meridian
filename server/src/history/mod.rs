//! SQL is built only from constants here; every value goes as a query parameter.

mod deploys;
mod heaviest;
mod labels;
mod metrics;
mod ranges;
mod series;
mod summary;
mod top;

use std::collections::HashSet;
use std::time::Duration;

use time::OffsetDateTime;

use crate::api::model::HistoryWarning;

pub use self::heaviest::heaviest;
pub use self::labels::Labeler;
pub use self::ranges::Scope;
pub use self::series::{SeriesQuery, series};
pub use self::summary::summary;
pub use self::top::top;
pub use crate::clickhouse::kept_days;
use crate::clickhouse::{ClickHouseError, Retention};
use crate::store::{Store, Tx};

pub const OTHER: &str = "other";

#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{message}")]
pub struct ParamError {
    pub message: String,
}

impl ParamError {
    pub fn new(message: impl Into<String>) -> Self {
        Self {
            message: message.into(),
        }
    }
}

#[derive(Debug, thiserror::Error)]
pub enum ReadError {
    #[error(transparent)]
    Param(#[from] ParamError),
    #[error("history")]
    ClickHouse(#[from] ClickHouseError),
    #[error("history: read the store")]
    Store(#[from] sqlx::Error),
}

pub async fn retention(store: &Store) -> Result<Retention, sqlx::Error> {
    let row = sqlx::query_as::<_, (i64, i64)>(
        "SELECT event_days, metrics_days FROM retention WHERE id = 1",
    )
    .fetch_optional(store.read())
    .await?;
    let Some((event_days, metrics_days)) = row else {
        return Ok(Retention::default());
    };
    Ok(Retention {
        event_days,
        metrics_days,
    })
}

pub async fn put_retention(
    tx: &mut Tx,
    retention: Retention,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE retention SET event_days = $1, metrics_days = $2, updated_at = $3 WHERE id = 1",
    )
    .bind(retention.event_days)
    .bind(retention.metrics_days)
    .bind(now)
    .execute(&mut **tx)
    .await
    .map(drop)
}

pub fn shorten(
    tables: &[&str],
    from: OffsetDateTime,
    now: OffsetDateTime,
    step: Duration,
    retention: Retention,
) -> (OffsetDateTime, Vec<HistoryWarning>) {
    let step = i64::try_from(step.as_secs()).unwrap_or(i64::MAX).max(1);
    let (from, warnings) = shorten_secs(
        tables,
        from.unix_timestamp(),
        now.unix_timestamp(),
        step,
        retention,
    );
    (
        OffsetDateTime::from_unix_timestamp(from).unwrap_or(now),
        warnings,
    )
}

fn shorten_secs(
    tables: &[&str],
    from: i64,
    now: i64,
    step: i64,
    retention: Retention,
) -> (i64, Vec<HistoryWarning>) {
    let mut from = from;
    let mut warnings = Vec::new();
    let mut seen = HashSet::new();
    for table in tables {
        if !seen.insert(*table) {
            continue;
        }
        let days = kept_days(table, retention);
        let oldest = now - days * 86_400;
        if from >= oldest {
            continue;
        }
        // Up to the next whole step, so the first point has all its data.
        let mut start = truncate(oldest, step);
        if start < oldest {
            start += step;
        }
        from = from.max(start);
        warnings.push(HistoryWarning::range_shortened(table, days));
    }
    (from, warnings)
}

fn truncate(secs: i64, step: i64) -> i64 {
    secs - secs.rem_euclid(step)
}

/// In one pass, so a value is never read as a template.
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
