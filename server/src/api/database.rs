//! Owned by server-obs: Settings → Database. Both databases are run beside
//! Meridian by the installer, so the page only reads their health; what it
//! changes is how long ClickHouse keeps history, and emptying it.
//!
//! - `GET /api/database` (getDatabase)
//! - `PUT /api/database/retention` (updateRetention)
//! - `DELETE /api/database/history` (deleteHistory)

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use time::OffsetDateTime;
use url::Url;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::history::HistoryFailure;
use super::model::{
    ClickHouseHealth, ClickHouseTable, Database, DeleteHistoryInput, FormErrors,
    HistoryUnavailable, PostgresHealth, RetentionInput,
};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::clickhouse::{ClickHouseError, Retention};
use crate::events::{self, Event};
use crate::form::FieldErrors;
use crate::history;

/// Retention's bounds, in days.
const RETENTION_DAYS: std::ops::RangeInclusive<i64> = 1..=365;
/// What the operator types to delete the history.
const DELETE_CONFIRM: &str = "meridian";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_database))
        .routes(routes!(update_retention))
        .routes(routes!(delete_history))
}

/// Postgres's health. It answers every signed-in request, so a failure here
/// is rare: the page says so rather than failing.
async fn postgres(state: &AppState) -> PostgresHealth {
    let store = &state.store;
    let mut out = PostgresHealth {
        ready: false,
        version: String::new(),
        address: store.address().to_owned(),
        database: String::new(),
        user: String::new(),
        bytes: None,
    };
    match store.about().await {
        Ok(about) => {
            out.ready = true;
            out.version = about.version;
            out.database = about.database;
            out.user = about.user;
            out.bytes = Some(about.bytes);
        }
        Err(err) => {
            tracing::warn!(
                error = crate::report::report(&err),
                "ask Postgres about itself"
            );
        }
    }
    out
}

/// ClickHouse's health, retention and tables. Its version and tables are
/// read only while it is ready.
async fn clickhouse(state: &AppState) -> Result<ClickHouseHealth, ApiError> {
    let retention = history::retention(&state.store).await?;
    let clickhouse = &state.clickhouse;
    let conn = clickhouse.conn();
    let mut out = ClickHouseHealth {
        ready: false,
        version: String::new(),
        address: address_of(&conn.url),
        database: conn.database.clone(),
        user: conn.user.clone(),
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
                    oldest: t.oldest,
                })
                .collect();
        }
        // Down meanwhile: the page says so.
        Err(err) if is_down(&err) || !clickhouse.ready() => {}
        Err(err) => {
            tracing::warn!(
                error = crate::report::report(&err),
                "read ClickHouse's tables"
            );
        }
    }
    Ok(out)
}

/// Down, rather than refusing something.
fn is_down(err: &ClickHouseError) -> bool {
    matches!(err.root(), ClickHouseError::Unavailable) || err.is_down()
}

/// `host[:port]` of ClickHouse's URL, as the page says where it is; the
/// URL as given when it isn't one.
fn address_of(raw: &str) -> String {
    let Ok(url) = Url::parse(raw) else {
        return raw.to_owned();
    };
    let host = url.host_str().unwrap_or_default();
    match url.port() {
        Some(port) => format!("{host}:{port}"),
        None => host.to_owned(),
    }
}

/// Records the change `action` with its summary, in `tx`.
async fn record(
    tx: &mut crate::store::Tx,
    user: i64,
    action: &str,
    summary: String,
    at: OffsetDateTime,
) -> Result<(), ApiError> {
    events::record(
        &mut **tx,
        Event {
            action,
            actor: Some(user),
            subject: None,
            details: events::summary(summary),
            at,
        },
    )
    .await
    .map_err(ApiError::internal)
}

/// The health of Postgres and ClickHouse, ClickHouse's retention and its tables
#[utoipa::path(
    get,
    path = "/api/database",
    operation_id = "getDatabase",
    responses(
        (status = 200, description = "The state.", body = Database),
        (status = 401, description = "Not signed in."),
    )
)]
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
#[utoipa::path(
    put,
    path = "/api/database/retention",
    operation_id = "updateRetention",
    request_body(content = RetentionInput, content_type = "application/json"),
    responses(
        (status = 204, description = "Saved."),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn update_retention(
    State(state): State<AppState>,
    signed_in: SignedIn,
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
    let now = OffsetDateTime::now_utc();
    let mut tx = state.store.write().await?;
    history::put_retention(&mut tx, retention, now).await?;
    let summary = format!(
        "Kept events {} days and metrics {} days",
        retention.event_days, retention.metrics_days
    );
    record(
        &mut tx,
        signed_in.user.id,
        "retention.updated",
        summary,
        now,
    )
    .await?;
    tx.commit().await?;
    // A connection that is down gets it when it comes back.
    if state.clickhouse.ready()
        && let Err(err) = state.clickhouse.apply_retention(retention).await
        && !is_down(&err)
    {
        tracing::warn!(error = crate::report::report(&err), "apply retention");
    }
    Ok(StatusCode::NO_CONTENT)
}

/// Empty every history table, keeping the schema
#[utoipa::path(
    delete,
    path = "/api/database/history",
    operation_id = "deleteHistory",
    request_body(content = DeleteHistoryInput, content_type = "application/json"),
    responses(
        (status = 204, description = "Deleted."),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "The confirmation doesn't match.", body = FormErrors),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn delete_history(
    State(state): State<AppState>,
    signed_in: SignedIn,
    JsonBody(input): JsonBody<DeleteHistoryInput>,
) -> Result<StatusCode, HistoryFailure> {
    if input.confirm.trim() != DELETE_CONFIRM {
        return Err(ApiError::invalid(FieldErrors::one(
            "confirm",
            format!("must be {DELETE_CONFIRM}"),
        ))
        .into());
    }
    let clickhouse = &state.clickhouse;
    HistoryFailure::check(clickhouse)?;
    clickhouse
        .truncate()
        .await
        .map_err(|err| HistoryFailure::of(clickhouse, err))?;
    let now = OffsetDateTime::now_utc();
    let mut tx = state.store.write().await.map_err(ApiError::from)?;
    record(
        &mut tx,
        signed_in.user.id,
        "history.deleted",
        "Deleted stored history".to_owned(),
        now,
    )
    .await?;
    tx.commit().await.map_err(ApiError::from)?;
    Ok(StatusCode::NO_CONTENT)
}
