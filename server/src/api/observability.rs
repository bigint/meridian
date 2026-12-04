//! Owned by server-obs: Settings' observability tab.
//!
//! - `GET /api/observability` (getObservability)
//! - `PUT /api/observability` (updateObservability): retention.
//! - `PUT /api/observability/connection` (connectObservability)
//! - `DELETE /api/observability/connection` (disconnectObservability)
//! - `DELETE /api/observability/data` (deleteObservabilityData)

use std::collections::BTreeMap;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use meridian_proto::agent::telemetry::SourceHealth;
use time::OffsetDateTime;
use url::Url;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::history::HistoryFailure;
use super::model::{
    ClickHouseConnectionInput, CollectServer, CollectSource, DeleteDataInput, FormErrors,
    HistoryOff, HistoryUnavailable, Observability, ObservabilityRetention, ObservabilityTable,
};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::clickhouse::{ClickHouseError, Conn, Retention};
use crate::events::{self, Event};
use crate::form::FieldErrors;
use crate::observability;
use crate::servers;

/// Retention's bounds, in days.
const RETENTION_DAYS: std::ops::RangeInclusive<i64> = 1..=365;
/// The database history goes in when the form leaves it blank.
const DEFAULT_DATABASE: &str = "meridian";
/// What the operator types to delete the data.
const DELETE_CONFIRM: &str = "meridian";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_observability, update_observability))
        .routes(routes!(connect_observability, disconnect_observability))
        .routes(routes!(delete_observability_data))
}

/// The page's state. ClickHouse's version and tables are read only while it
/// is connected and ready.
async fn state_of(state: &AppState) -> Result<Observability, ApiError> {
    let settings = observability::settings(&state.store).await?;
    let clickhouse = &state.clickhouse;
    let mut out = Observability {
        connected: clickhouse.connected(),
        user: settings.url.as_ref().and(settings.user),
        database: settings.url.as_ref().and(settings.database),
        connected_at: settings.url.as_ref().and(settings.connected_at),
        url: settings.url,
        ready: false,
        version: String::new(),
        event_days: settings.retention.event_days,
        metrics_days: settings.retention.metrics_days,
        tables: Vec::new(),
        servers: Vec::new(),
    };
    if out.connected && clickhouse.ready() {
        match clickhouse.stats().await {
            Ok((tables, version)) => {
                out.ready = true;
                out.version = version;
                out.tables = tables
                    .into_iter()
                    .map(|t| ObservabilityTable {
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
    }
    for server in servers::live(state.store.read()).await? {
        let health = server
            .collect_health
            .as_deref()
            .filter(|h| !h.is_empty())
            .map(serde_json::from_str::<BTreeMap<String, SourceHealth>>)
            .transpose()
            .unwrap_or_else(|err| {
                tracing::warn!(server_id = server.id, error = %err, "read a server's collection health");
                None
            })
            .unwrap_or_default();
        out.servers.push(CollectServer {
            server_id: server.id,
            name: server.name,
            reported_at: server.collect_reported_at,
            sources: health
                .into_iter()
                .map(|(source, h)| {
                    let source_health = CollectSource {
                        last_batch_at: h.last_batch_at,
                        rows_dropped_1h: i64::try_from(h.rows_dropped_1h).unwrap_or(i64::MAX),
                        last_error: Some(h.last_error).filter(|e| !e.is_empty()),
                    };
                    (source, source_health)
                })
                .collect(),
        });
    }
    Ok(out)
}

/// Off or down, rather than refusing something.
fn is_down(err: &ClickHouseError) -> bool {
    matches!(
        err.root(),
        ClickHouseError::NotConnected | ClickHouseError::Unavailable
    ) || err.is_down()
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

/// The ClickHouse connection, its health and tables, retention, and each server's collection
#[utoipa::path(
    get,
    path = "/api/observability",
    operation_id = "getObservability",
    responses(
        (status = 200, description = "The state.", body = Observability),
        (status = 401, description = "Not signed in."),
    )
)]
async fn get_observability(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Observability>, ApiError> {
    state_of(&state).await.map(Json)
}

/// Save retention; applied at once while connected
#[utoipa::path(
    put,
    path = "/api/observability",
    operation_id = "updateObservability",
    request_body(content = ObservabilityRetention, content_type = "application/json"),
    responses(
        (status = 204, description = "Saved."),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn update_observability(
    State(state): State<AppState>,
    signed_in: SignedIn,
    JsonBody(input): JsonBody<ObservabilityRetention>,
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
    observability::put_retention(&mut tx, retention, now).await?;
    let summary = format!(
        "Kept events {} days and metrics {} days",
        retention.event_days, retention.metrics_days
    );
    record(
        &mut tx,
        signed_in.user.id,
        "observability.updated",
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

/// 422 with `message` under `field`.
fn connect_error(field: &str, message: impl Into<String>) -> ApiError {
    ApiError::invalid(FieldErrors::one(field, message))
}

/// The URL, when it is ClickHouse's HTTP interface: http or https, a host,
/// and nothing past it but a `/`.
fn interface(raw: &str) -> Option<Url> {
    let url = Url::parse(raw).ok()?;
    let fits = matches!(url.scheme(), "http" | "https")
        && url.host_str().is_some_and(|h| !h.is_empty())
        && url.username().is_empty()
        && url.password().is_none()
        && url.query().is_none()
        && url.fragment().is_none()
        && url.path() == "/";
    fits.then_some(url)
}

/// `host[:port]`, as the events say where ClickHouse is.
fn host_of(url: &Url) -> String {
    let host = url.host_str().unwrap_or_default();
    match url.port() {
        Some(port) => format!("{host}:{port}"),
        None => host.to_owned(),
    }
}

/// Whether `raw` has `url`'s scheme, host and port, a missing port read as
/// the scheme's default.
fn same_origin(raw: &str, url: &Url) -> bool {
    Url::parse(raw).is_ok_and(|saved| {
        saved.scheme() == url.scheme()
            && saved.host_str() == url.host_str()
            && saved.port_or_known_default() == url.port_or_known_default()
    })
}

/// Connect ClickHouse (or change it); a blank password keeps the saved one for the same scheme, host and port
#[utoipa::path(
    put,
    path = "/api/observability/connection",
    operation_id = "connectObservability",
    request_body(content = ClickHouseConnectionInput, content_type = "application/json"),
    responses(
        (status = 200, description = "Connected and saved.", body = Observability),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "The form has problems, or ClickHouse refused; its message is under \"connection\".", body = FormErrors),
    )
)]
async fn connect_observability(
    State(state): State<AppState>,
    signed_in: SignedIn,
    JsonBody(input): JsonBody<ClickHouseConnectionInput>,
) -> Result<Json<Observability>, ApiError> {
    let mut conn = Conn {
        url: input.url.trim().to_owned(),
        user: input.user.trim().to_owned(),
        password: input.password,
        database: input.database.trim().to_owned(),
    };
    if conn.database.is_empty() {
        DEFAULT_DATABASE.clone_into(&mut conn.database);
    }
    if conn.url.is_empty() {
        return Err(connect_error("url", "can't be blank"));
    }
    let Some(url) = interface(&conn.url) else {
        return Err(connect_error(
            "url",
            "must be ClickHouse's HTTP interface, such as https://abc.clickhouse.cloud:8443",
        ));
    };
    let Some(vault) = state.vault.as_ref() else {
        return Err(connect_error(
            "connection",
            "can't be kept without MERIDIAN_SECRETS_KEY",
        ));
    };
    let clickhouse = &state.clickhouse;
    // One at a time, so what is saved is what is in use.
    let _changing = clickhouse.changing().await;
    if conn.password.is_empty() {
        // The saved password goes only where it went before: a new scheme,
        // host or port needs its own.
        let saved = observability::load(&state.store, Some(vault))
            .await
            .map_err(ApiError::internal)?;
        if let Some(saved) = saved {
            if !same_origin(&saved.url, &url) {
                return Err(connect_error(
                    "connection",
                    "Enter the password for the new URL.",
                ));
            }
            conn.password = saved.password;
        }
    }
    let retention = crate::history::retention(&state.store).await?;
    let previous = clickhouse.conn();
    if let Err(err) = clickhouse.connect(conn.clone(), retention).await {
        return Err(connect_error("connection", err.0));
    }
    let now = OffsetDateTime::now_utc();
    let saved = async {
        let mut tx = state.store.write().await?;
        observability::save(&mut tx, vault, &conn, now)
            .await
            .map_err(ApiError::internal)?;
        let summary = format!("Connected ClickHouse at {}", host_of(&url));
        record(
            &mut tx,
            signed_in.user.id,
            "observability.connected",
            summary,
            now,
        )
        .await?;
        tx.commit().await?;
        Ok::<_, ApiError>(())
    }
    .await;
    if let Err(err) = saved {
        // Not kept, so not used: back to what was.
        match previous {
            Some(previous) => clickhouse.use_conn(previous),
            None => clickhouse.disconnect(),
        }
        return Err(err);
    }
    state.live.changed();
    state_of(&state).await.map(Json)
}

/// Stop keeping history and forget the login; the data stays in ClickHouse
#[utoipa::path(
    delete,
    path = "/api/observability/connection",
    operation_id = "disconnectObservability",
    responses(
        (status = 204, description = "Disconnected."),
        (status = 401, description = "Not signed in."),
    )
)]
async fn disconnect_observability(
    State(state): State<AppState>,
    signed_in: SignedIn,
) -> Result<StatusCode, ApiError> {
    let clickhouse = &state.clickhouse;
    let host = clickhouse
        .conn()
        .and_then(|conn| Url::parse(&conn.url).ok())
        .map(|url| host_of(&url));
    let _changing = clickhouse.changing().await;
    // Forgotten in the store first, so a failure doesn't bring it back at
    // the next start.
    let now = OffsetDateTime::now_utc();
    let mut tx = state.store.write().await?;
    observability::clear(&mut tx, now)
        .await
        .map_err(ApiError::internal)?;
    let summary = match host {
        Some(host) => format!("Disconnected ClickHouse at {host}"),
        None => "Disconnected ClickHouse".to_owned(),
    };
    record(
        &mut tx,
        signed_in.user.id,
        "observability.disconnected",
        summary,
        now,
    )
    .await?;
    tx.commit().await?;
    clickhouse.disconnect();
    state.live.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Empty every history table, keeping the schema
#[utoipa::path(
    delete,
    path = "/api/observability/data",
    operation_id = "deleteObservabilityData",
    request_body(content = DeleteDataInput, content_type = "application/json"),
    responses(
        (status = 204, description = "Deleted."),
        (status = 401, description = "Not signed in."),
        (status = 409, response = HistoryOff),
        (status = 422, description = "The confirmation doesn't match.", body = FormErrors),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn delete_observability_data(
    State(state): State<AppState>,
    signed_in: SignedIn,
    JsonBody(input): JsonBody<DeleteDataInput>,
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
        "observability.data_deleted",
        "Deleted stored history".to_owned(),
        now,
    )
    .await?;
    tx.commit().await.map_err(ApiError::from)?;
    Ok(StatusCode::NO_CONTENT)
}
