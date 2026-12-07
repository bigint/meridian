//! Changes are serialized and saved before answering; health checks block only the same service.

use std::collections::HashMap;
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
use crate::remote::Remote;
use crate::service::{Service, valid_name};
use crate::state::{self, StateError};
use crate::table::{Table, Target, normalize_host};
use crate::trace::Region;
use crate::trust::MeshPeers;
use meridian_proto::duration::format_duration;
use meridian_proto::proxy::{DRAIN_TIMEOUT, DeployRequest, ErrorBody, Mesh};
use meridian_proto::runtime::report;

const BODY_LIMIT: usize = 1 << 20;
const DEFAULT_HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);

#[derive(Debug, Clone)]
pub struct ControlState {
    pub table: Arc<Table>,
    pub remote: Arc<Remote>,
    pub peers: Arc<MeshPeers>,
    pub region: Arc<Region>,
    pub health: HealthClient,
    /// Never held across a health check or a drain.
    pub changes: Arc<Mutex<()>>,
    /// Keeps each service's deploys and removes in order, health checks included.
    pub services: Arc<ServiceLocks>,
    pub instance: Arc<str>,
}

impl ControlState {
    async fn lock(&self) -> OwnedMutexGuard<()> {
        Arc::clone(&self.changes).lock_owned().await
    }

    async fn save_services(&self, guard: OwnedMutexGuard<()>) -> Result<(), StateError> {
        let services = self.table.services();
        persist(guard, async move { state::save_services(&services).await }).await
    }
}

/// FIFO; dropped from the map once nobody holds or waits for it.
#[derive(Debug, Default)]
pub struct ServiceLocks(std::sync::Mutex<HashMap<String, Arc<Mutex<()>>>>);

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

/// Runs even if the request goes away, so two writes of the state never overlap.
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

pub fn router(ctx: ControlState) -> Router {
    Router::new()
        .route("/services", get(list))
        .route("/services/{name}", put(deploy).delete(remove))
        .route("/mesh", put(set_mesh))
        .route("/instance", get(instance))
        .with_state(ctx)
}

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

async fn read_json<T: DeserializeOwned>(body: Body, what: &str) -> ApiResult<T> {
    let bytes = axum::body::to_bytes(body, BODY_LIMIT)
        .await
        .map_err(|err| ApiError::bad_request(format!("{what}: {}", report(&err))))?;
    serde_json::from_slice(&bytes).map_err(|err| ApiError::bad_request(format!("{what}: {err}")))
}

fn duration(millis: Option<u64>) -> Option<Duration> {
    millis.filter(|&ms| ms != 0).map(Duration::from_millis)
}

/// Stopping the old container is the caller's job either way.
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
    let health_timeout = duration(req.health_timeout_ms).unwrap_or(DEFAULT_HEALTH_TIMEOUT);
    let wait = duration(req.wait_ms);
    let probe = health_probe(&req)?;
    let service = Service {
        name,
        target: req.target,
        hosts: req.hosts,
    };

    let (in_order, guard) = wait_ready(&ctx, &service.name, &probe, health_timeout, wait).await?;

    let name = service.name.clone();
    let old = ctx.table.swap(service);
    let saved = ctx.save_services(guard).await;
    drop(in_order);

    // Drain outside the lock, and before answering so a stop right after drops nothing.
    if let Some(old) = old {
        drain(&name, &old, DRAIN_TIMEOUT).await;
    }
    saved.map_err(|err| {
        ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            format!("service is live but not persisted: {}", report(&err)),
        )
    })?;
    Ok(Json(json!({ "status": "ok" })))
}

/// No path checks only a connect; a path is asked by the first host, as a visitor would.
fn health_probe(req: &DeployRequest) -> ApiResult<Probe> {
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
    Ok(probe)
}

/// Bounds the queue and health check together; once past, the caller discards this container.
async fn wait_ready(
    ctx: &ControlState,
    name: &str,
    probe: &Probe,
    health_timeout: Duration,
    wait: Option<Duration>,
) -> ApiResult<(ServiceGuard, OwnedMutexGuard<()>)> {
    let not_switched =
        || ApiError::new(StatusCode::GATEWAY_TIMEOUT, "not switched: the wait passed");
    let deadline = wait.and_then(|wait| Instant::now().checked_add(wait));
    let ready = async {
        let in_order = ctx.services.lock(name).await;
        wait_healthy(&ctx.health, probe, HEALTH_INTERVAL, health_timeout).await?;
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
    Ok((in_order, guard))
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

async fn instance(State(ctx): State<ControlState>) -> Json<String> {
    Json(ctx.instance.to_string())
}

async fn set_mesh(State(ctx): State<ControlState>, body: Body) -> ApiResult<StatusCode> {
    let mesh: Mesh = read_json(body, "invalid mesh").await?;
    let guard = ctx.lock().await;
    ctx.remote.set(mesh.routes);
    ctx.peers.set(mesh.peers);
    ctx.region.set(mesh.region.as_deref());
    let mesh = Mesh {
        routes: ctx.remote.routes(),
        peers: ctx.peers.get(),
        region: ctx.region.get().map(|region| String::clone(&region)),
    };
    persist(guard, async move { state::save_mesh(&mesh).await })
        .await
        .map_err(|err| {
            ApiError::new(
                StatusCode::INTERNAL_SERVER_ERROR,
                format!("mesh set but not persisted: {}", report(&err)),
            )
        })?;
    Ok(StatusCode::NO_CONTENT)
}
