//! The control API's server side. Deploys, removes, and changes to the
//! remote routes, the mesh's peers and the region are serialised, and each is saved
//! before it is answered. A deploy's health check runs outside that: only
//! deploys and removes of the same service wait for it.

use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::{Arc, PoisonError};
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

use crate::health::{HealthClient, HealthError, Probe, wait_healthy};
use crate::remote::{Remote, Routes};
use crate::service::{Service, valid_name};
use crate::state::{self, StateError};
use crate::table::{Table, Target, normalize_host};
use crate::trace::Region;
use crate::trust::MeshPeers;
use meridian_proto::duration::{format_duration, parse_duration};
use meridian_proto::proxy::{DRAIN_TIMEOUT, DeployRequest, ErrorBody, Peers};
use meridian_proto::runtime::report;

const BODY_LIMIT: usize = 1 << 20;
const DEFAULT_HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);

/// What the control API works on.
#[derive(Debug, Clone)]
pub struct ControlState {
    pub table: Arc<Table>,
    pub remote: Arc<Remote>,
    pub peers: Arc<MeshPeers>,
    pub region: Arc<Region>,
    pub state_path: PathBuf,
    pub remote_path: PathBuf,
    pub peers_path: PathBuf,
    pub region_path: PathBuf,
    pub health: HealthClient,
    /// Serialises the changes to the table, the remote routes and the
    /// peers, with the saves after them. Never held across a health check
    /// or a drain.
    pub changes: Arc<Mutex<()>>,
    /// Keeps each service's deploys and removes in the order they came,
    /// health checks included.
    pub services: Arc<ServiceLocks>,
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

/// One lock per service with a deploy or remove under way. Each is FIFO,
/// and dropped from the map once nobody holds or waits for it.
#[derive(Debug, Default)]
pub struct ServiceLocks(std::sync::Mutex<HashMap<String, Arc<Mutex<()>>>>);

/// A service's lock, held.
struct ServiceGuard {
    locks: Arc<ServiceLocks>,
    name: String,
    guard: Option<OwnedMutexGuard<()>>,
}

impl ServiceLocks {
    async fn lock(self: &Arc<Self>, name: &str) -> ServiceGuard {
        let lock = Arc::clone(
            self.0
                .lock()
                .unwrap_or_else(PoisonError::into_inner)
                .entry(name.to_owned())
                .or_default(),
        );
        ServiceGuard {
            locks: Arc::clone(self),
            name: name.to_owned(),
            guard: Some(lock.lock_owned().await),
        }
    }
}

impl Drop for ServiceGuard {
    fn drop(&mut self) {
        let mut locks = self.locks.0.lock().unwrap_or_else(PoisonError::into_inner);
        drop(self.guard.take());
        // Only the map's own reference left: nobody holds or waits for it.
        if locks
            .get(&self.name)
            .is_some_and(|lock| Arc::strong_count(lock) == 1)
        {
            locks.remove(&self.name);
        }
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
        .route("/peers", put(set_peers))
        .route("/region", put(set_region))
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
        duration("drain_timeout", req.drain_timeout.as_deref())?.unwrap_or(DRAIN_TIMEOUT);
    let wait = duration("wait", req.wait.as_deref())?;
    // Without a path the target only has to take connections; with one it
    // is asked as the service, by its first host, as a visitor would ask.
    let probe = match req.health_path.as_deref() {
        None | Some("") => Probe::Connect(req.target.clone()),
        Some(path) => {
            let slash = if path.starts_with('/') { "" } else { "/" };
            let url = format!("http://{}{slash}{path}", req.target);
            let uri = url.parse().map_err(|err| {
                ApiError::bad_request(format!("invalid health URL {url:?}: {err}"))
            })?;
            let host = req
                .hosts
                .iter()
                .map(|host| normalize_host(host))
                .find(|host| !host.is_empty())
                .unwrap_or_default();
            Probe::Get { uri, host }
        }
    };
    let service = Service {
        name,
        target: req.target,
        hosts: req.hosts,
    };

    // --wait bounds the queues and the health check together. Once it
    // passes this target is never switched in: the caller discards its
    // container next.
    let not_switched = || ApiError::new(StatusCode::GATEWAY_TIMEOUT, "not switched: --wait passed");
    let deadline = wait.and_then(|wait| Instant::now().checked_add(wait));
    let ready = async {
        let in_order = ctx.services.lock(&service.name).await;
        wait_healthy(&ctx.health, &probe, HEALTH_INTERVAL, health_timeout).await?;
        Ok((in_order, ctx.lock().await))
    };
    let ready = match deadline {
        Some(deadline) => tokio::time::timeout_at(deadline, ready)
            .await
            .map_err(|_| not_switched())?,
        None => ready.await,
    };
    let (in_order, guard) = ready.map_err(|err: HealthError| {
        ApiError::new(StatusCode::UNPROCESSABLE_ENTITY, err.to_string())
    })?;
    // The deadline may pass between the last health check and here.
    if deadline.is_some_and(|deadline| Instant::now() >= deadline) {
        return Err(not_switched());
    }

    let name = service.name.clone();
    let old = ctx.table.swap(service);
    let saved = ctx.save_services(guard).await;
    drop(in_order);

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
    let in_order = ctx.services.lock(&name).await;
    let guard = ctx.lock().await;
    let Some(old) = ctx.table.remove(&name) else {
        return Err(ApiError::new(
            StatusCode::NOT_FOUND,
            format!("no service \"{name}\""),
        ));
    };
    let saved = ctx.save_services(guard).await;
    drop(in_order);

    drain(&name, &old, DRAIN_TIMEOUT).await;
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

async fn set_region(State(ctx): State<ControlState>, body: Body) -> ApiResult<StatusCode> {
    let region: String = read_json(body, "invalid region").await?;
    let guard = ctx.lock().await;
    ctx.region.set(&region);
    let (path, region) = (ctx.region_path.clone(), ctx.region.get());
    persist(
        guard,
        async move { state::save_region(&path, &region).await },
    )
    .await
    .map_err(|err| {
        ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("region set but not persisted: {}", report(&err)),
        )
    })?;
    Ok(StatusCode::NO_CONTENT)
}

async fn get_remote(State(ctx): State<ControlState>) -> Json<Routes> {
    Json(ctx.remote.routes())
}

async fn set_peers(State(ctx): State<ControlState>, body: Body) -> ApiResult<StatusCode> {
    let peers: Peers = read_json(body, "invalid peers").await?;
    let guard = ctx.lock().await;
    ctx.peers.set(peers);
    let (path, peers) = (ctx.peers_path.clone(), ctx.peers.get());
    persist(guard, async move { state::save_peers(&path, &peers).await })
        .await
        .map_err(|err| {
            ApiError::new(
                StatusCode::INTERNAL_SERVER_ERROR,
                format!("peers set but not persisted: {}", report(&err)),
            )
        })?;
    Ok(StatusCode::NO_CONTENT)
}
