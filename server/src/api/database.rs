use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{delete, get, put};
use meridian_proto::runtime::report;

use super::model::{ClickHouseHealth, ClickHouseTable, Database, PostgresHealth, RetentionInput};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::clickhouse::Retention;
use crate::form::FieldErrors;
use crate::{history, store};

const RETENTION_DAYS: std::ops::RangeInclusive<i64> = 1..=365;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/database", get(get_database))
        .route("/api/database/retention", put(update_retention))
        .route("/api/database/history", delete(delete_history))
}

/// A failure here is rare: the page says so rather than failing.
async fn postgres(state: &AppState) -> PostgresHealth {
    let store = &state.store;
    let mut out = PostgresHealth {
        ready: false,
        version: String::new(),
        bytes: None,
    };
    match store.about().await {
        Ok(about) => {
            out.ready = true;
            out.version = about.version;
            out.bytes = Some(about.bytes);
        }
        Err(err) => {
            tracing::warn!(error = report(&err), "ask Postgres about itself");
        }
    }
    out
}

async fn clickhouse(state: &AppState) -> Result<ClickHouseHealth, ApiError> {
    let retention = history::retention(&state.store).await?;
    let clickhouse = &state.clickhouse;
    let mut out = ClickHouseHealth {
        ready: false,
        version: String::new(),
        event_days: retention.event_days,
        metrics_days: retention.metrics_days,
        tables: Vec::new(),
    };
    if !clickhouse.ready() {
        return Ok(out);
    }
    match clickhouse.stats().await {
        Ok((tables, version)) => {
            out.ready = true;
            out.version = version;
            out.tables = tables
                .into_iter()
                .map(|t| ClickHouseTable {
                    table: t.table.to_owned(),
                    rows: i64::try_from(t.rows).unwrap_or(i64::MAX),
                    bytes: i64::try_from(t.bytes).unwrap_or(i64::MAX),
                })
                .collect();
        }
        // Down meanwhile: the page says so.
        Err(err) if err.is_unavailable() || !clickhouse.ready() => {}
        Err(err) => {
            tracing::warn!(error = report(&err), "read ClickHouse's tables");
        }
    }
    Ok(out)
}

/// The health of Postgres and ClickHouse, ClickHouse's retention and its tables
async fn get_database(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Database>, ApiError> {
    let (postgres, clickhouse) = tokio::join!(postgres(&state), clickhouse(&state));
    Ok(Json(Database {
        postgres,
        clickhouse: clickhouse?,
    }))
}

/// Save how long history keeps data; applied at once while ClickHouse answers
async fn update_retention(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<RetentionInput>,
) -> Result<StatusCode, ApiError> {
    let mut errors = FieldErrors::new();
    for (field, days) in [
        ("event_days", input.event_days),
        ("metrics_days", input.metrics_days),
    ] {
        if !RETENTION_DAYS.contains(&days) {
            errors.add(
                field,
                format!(
                    "must be {}–{} days",
                    RETENTION_DAYS.start(),
                    RETENTION_DAYS.end()
                ),
            );
        }
    }
    errors.into_result()?;
    let retention = Retention {
        event_days: input.event_days,
        metrics_days: input.metrics_days,
    };
    let now = store::now();
    let mut tx = state.store.write().await?;
    history::put_retention(&mut tx, retention, now).await?;
    tx.commit().await?;
    // While ClickHouse is down this logs; the keeper applies it when ClickHouse is back.
    state.clickhouse.apply_saved_retention(&state.store).await;
    Ok(StatusCode::NO_CONTENT)
}

/// Empty every history table, keeping the schema
async fn delete_history(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<StatusCode, ApiError> {
    let clickhouse = &state.clickhouse;
    super::history::check(clickhouse)?;
    clickhouse
        .truncate()
        .await
        .map_err(|err| super::history::failed(clickhouse, err))?;
    Ok(StatusCode::NO_CONTENT)
}
