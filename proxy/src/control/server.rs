//! The control API's server side. Deploys, removes and remote-route changes
//! are serialised, and each is saved before it is answered.

use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use axum::body::Body;
use axum::extract::{Path, State};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, put};
use axum::{Json, Router};
use http::StatusCode;
use serde::de::DeserializeOwned;
use serde_json::{Value, json};
use tokio::sync::{Mutex, OwnedMutexGuard};
use tokio::time::Instant;

use crate::health::{HealthClient, wait_healthy};
use crate::remote::{Remote, Routes};
use crate::report::report;
use crate::service::{Service, valid_name};
use crate::state::{self, StateError};
use crate::table::{Table, Target, normalize_host};
use meridian_proto::duration::{format_duration, parse_duration};
use meridian_proto::proxy::{DeployRequest, ErrorBody};

const BODY_LIMIT: usize = 1 << 20;
const DEFAULT_HEALTH_PATH: &str = "/up";
const DEFAULT_HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
const DEFAULT_DRAIN_TIMEOUT: Duration = Duration::from_secs(30);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);
const REMOVE_DRAIN_TIMEOUT: Duration = Duration::from_secs(30);

/// What the control API works on.
#[derive(Debug, Clone)]
pub struct ControlState {
    pub table: Arc<Table>,
    pub remote: Arc<Remote>,
    pub state_path: PathBuf,
    pub remote_path: PathBuf,
    pub health: HealthClient,
    /// Serialises deploys, removes and remote-route changes, with the saves
    /// after them.
    pub changes: Arc<Mutex<()>>,
}

impl ControlState {
    async fn lock(&self) -> OwnedMutexGuard<()> {
        Arc::clone(&self.changes).lock_owned().await
    }

    /// Saves the services as they are now, holding `guard` until the file
    /// is written.
    async fn save_services(&self, guard: OwnedMutexGuard<()>) -> Result<(), StateError> {
        let (path, services) = (self.state_path.clone(), self.table.services());
        persist(guard, async move {
            state::save_services(&path, &services).await
        })
        .await
    }
}

/// Runs `save` to the end with `guard` held, even if the request that
/// started it goes away: the next change waits until this one is on disk,
/// so two writes of the state never overlap.
async fn persist<F>(guard: OwnedMutexGuard<()>, save: F) -> Result<(), StateError>
where
    F: Future<Output = Result<(), StateError>> + Send + 'static,
{
    tokio::spawn(async move {
        let saved = save.await;
        drop(guard);
        saved
    })
    .await?
}

/// The control API's routes.
pub fn router(ctx: ControlState) -> Router {
    Router::new()
        .route("/services", get(list))
        .route("/services/{name}", put(deploy).delete(remove))
        .route("/remote", get(get_remote).put(set_remote))
        .with_state(ctx)
}

/// An error answer: its status, and `{"error": message}`.
#[derive(Debug)]
struct ApiError {
    status: StatusCode,
    message: String,
}

impl ApiError {
    fn new(status: StatusCode, message: impl Into<String>) -> Self {
        Self {
            status,
            message: message.into(),
        }
    }

    fn bad_request(message: impl Into<String>) -> Self {
        Self::new(StatusCode::BAD_REQUEST, message)
    }

    fn invalid_name(name: &str) -> Self {
        Self::bad_request(format!("invalid service name {name:?}"))
    }
}

impl IntoResponse for ApiError {
    fn into_response(self) -> Response {
        let body = ErrorBody {
            error: self.message,
        };
        (self.status, Json(body)).into_response()
    }
}

type ApiResult<T> = Result<T, ApiError>;

/// Reads a JSON body of at most [`BODY_LIMIT`] bytes. `what` starts the
/// error message.
async fn read_json<T: DeserializeOwned>(body: Body, what: &str) -> ApiResult<T> {
    let bytes = axum::body::to_bytes(body, BODY_LIMIT)
        .await
        .map_err(|err| ApiError::bad_request(format!("{what}: {}", report(&err))))?;
    serde_json::from_slice(&bytes).map_err(|err| ApiError::bad_request(format!("{what}: {err}")))
}

/// A duration field: `None` when missing, empty or zero.
fn duration(label: &str, value: Option<&str>) -> ApiResult<Option<Duration>> {
    let Some(value) = value.filter(|v| !v.is_empty()) else {
        return Ok(None);
    };
    let parsed = parse_duration(value)
        .map_err(|err| ApiError::bad_request(format!("invalid {label} {value:?}: {err}")))?;
    Ok(Some(parsed).filter(|d| !d.is_zero()))
}

/// Waits for `old` to drain, logging when it runs out of time. Stopping the
/// old container is the caller's job either way.
async fn drain(service: &str, old: &Target, timeout: Duration) {
    if let Err(err) = old.drain(timeout).await {
        tracing::warn!(
            service,
            old_target = old.addr(),
            timeout = %format_duration(timeout),
            error = %err,
            "drain timed out; old target still has requests in flight",
        );
    }
}

async fn deploy(
    State(ctx): State<ControlState>,
    Path(name): Path<String>,
    body: Body,
) -> ApiResult<Json<Value>> {
    if !valid_name(&name) {
        return Err(ApiError::invalid_name(&name));
    }
    let req: DeployRequest = read_json(body, "invalid request body").await?;
    if req.target.is_empty() {
        return Err(ApiError::bad_request("target is required"));
    }
    if req.hosts.iter().all(|host| normalize_host(host).is_empty()) {
        return Err(ApiError::bad_request("at least one host is required"));
    }
    let health_timeout = duration("health_timeout", req.health_timeout.as_deref())?
        .unwrap_or(DEFAULT_HEALTH_TIMEOUT);
    let drain_timeout =
        duration("drain_timeout", req.drain_timeout.as_deref())?.unwrap_or(DEFAULT_DRAIN_TIMEOUT);
    let wait = duration("wait", req.wait.as_deref())?;
    let health_path = match req.health_path.as_deref() {
        None | Some("") => DEFAULT_HEALTH_PATH.to_owned(),
        Some(path) if path.starts_with('/') => path.to_owned(),
        Some(path) => format!("/{path}"),
    };
    let url = format!("http://{}{health_path}", req.target);
    let service = Service {
        name,
        target: req.target,
        hosts: req.hosts,
        log_request_headers: req.log_request_headers,
    };

    // --wait bounds the queue and the health check together. Once it passes
    // this target is never switched in: the caller discards its container
    // next.
    let not_switched = || ApiError::new(StatusCode::GATEWAY_TIMEOUT, "not switched: --wait passed");
    let deadline = wait.and_then(|wait| Instant::now().checked_add(wait));
    let ready = async {
        let guard = ctx.lock().await;
        wait_healthy(&ctx.health, &url, HEALTH_INTERVAL, health_timeout)
            .await
            .map(|()| guard)
    };
    let ready = match deadline {
        Some(deadline) => tokio::time::timeout_at(deadline, ready)
            .await
            .map_err(|_| not_switched())?,
        None => ready.await,
    };
    let guard =
        ready.map_err(|err| ApiError::new(StatusCode::UNPROCESSABLE_ENTITY, err.to_string()))?;
    // The deadline may pass between the last health check and here.
    if deadline.is_some_and(|deadline| Instant::now() >= deadline) {
        return Err(not_switched());
    }

    let name = service.name.clone();
    let old = ctx.table.swap(service);
    let saved = ctx.save_services(guard).await;

    // Drain outside the lock, so a slow drain doesn't hold up other changes,
    // and before answering, so a caller that stops the old container next
    // drops nothing.
    if let Some(old) = old {
        drain(&name, &old, drain_timeout).await;
    }
    saved.map_err(|err| {
        ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("service is live but not persisted: {}", report(&err)),
        )
    })?;
    Ok(Json(json!({ "status": "ok" })))
}

async fn remove(
    State(ctx): State<ControlState>,
    Path(name): Path<String>,
) -> ApiResult<StatusCode> {
    if !valid_name(&name) {
        return Err(ApiError::invalid_name(&name));
    }
    let guard = ctx.lock().await;
    let Some(old) = ctx.table.remove(&name) else {
        return Err(ApiError::new(
            StatusCode::NOT_FOUND,
            format!("no service \"{name}\""),
        ));
    };
    let saved = ctx.save_services(guard).await;

    drain(&name, &old, REMOVE_DRAIN_TIMEOUT).await;
    saved.map_err(|err| {
        ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("service removed but not persisted: {}", report(&err)),
        )
    })?;
    Ok(StatusCode::NO_CONTENT)
}

async fn list(State(ctx): State<ControlState>) -> Json<Vec<Service>> {
    Json(ctx.table.services())
}

async fn set_remote(State(ctx): State<ControlState>, body: Body) -> ApiResult<StatusCode> {
    // `null` clears the routes, as `{}` does.
    let routes: Option<Routes> = read_json(body, "invalid routes").await?;
    let guard = ctx.lock().await;
    ctx.remote.set(routes.unwrap_or_default());
    let (path, routes) = (ctx.remote_path.clone(), ctx.remote.routes());
    persist(
        guard,
        async move { state::save_remote(&path, &routes).await },
    )
    .await
    .map_err(|err| {
        ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("routes set but not persisted: {}", report(&err)),
        )
    })?;
    Ok(StatusCode::NO_CONTENT)
}

async fn get_remote(State(ctx): State<ControlState>) -> Json<Routes> {
    Json(ctx.remote.routes())
}
