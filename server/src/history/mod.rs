//! Owned by server-obs: history, read from ClickHouse. The series (one
//! metric over a range, grouped, with deploy markers), the summary tiles and
//! the top lists the pages chart, for one scope (the fleet, a server, a
//! project, a service or a deployment) over a named range; how long each
//! table keeps data; and the names series groups are labelled with.
//!
//! Every value reaches ClickHouse as a query parameter. The SQL is put
//! together only from constants in this module, chosen by enums.
//!
//! Interface others use (MQL, owned by server-mql): [`retention`],
//! [`kept_days`], [`shorten`], [`Labeler`] and [`ParamError`]. The API
//! (`api::history`) calls [`series`], [`summary`] and [`top`]; Settings
//! (`api::database`) saves retention with [`put_retention`].

mod deploys;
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

pub use self::labels::Labeler;
pub use self::ranges::Scope;
pub use self::series::{SeriesQuery, series};
pub use self::summary::summary;
pub use self::top::top;
pub use crate::clickhouse::kept_days;
use crate::clickhouse::{ClickHouseError, Retention};
use crate::store::{Store, Tx};

/// The group of the series past the top ten.
pub const OTHER: &str = "other";

/// A parameter a page sent that history can't use; its message is shown.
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

/// Why a history read failed.
#[derive(Debug, thiserror::Error)]
pub enum ReadError {
    /// The request asks for something history can't answer as asked.
    #[error(transparent)]
    Param(#[from] ParamError),
    #[error("history")]
    ClickHouse(#[from] ClickHouseError),
    #[error("history: read the store")]
    Store(#[from] sqlx::Error),
}

/// How long the settings keep each kind of data.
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

/// Keeps `retention` as the settings. Pass a write transaction.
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

/// Moves `from` up to the oldest whole `step` every table still keeps, and
/// says so once a table (`W_RANGE_SHORTENED`).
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

/// [`shorten`] in Unix seconds.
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

/// `secs` down to a whole multiple of `step`.
fn truncate(secs: i64, step: i64) -> i64 {
    secs - secs.rem_euclid(step)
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
