//! Owned by server-fleet: the servers pages and the fleet-wide lists.
//!
//! - `GET /api/servers` (listServers)
//! - `GET /api/servers/{id}` (getServer)
//! - `PUT /api/servers/{id}/location` (updateServerLocation)
//! - `GET /api/deployments` (listRecentDeployments): the fleet's recent
//!   deployments.

use std::collections::{BTreeMap, HashMap};
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use meridian_proto::agent::telemetry::{SourceHealth, Table};
use sqlx::PgConnection;
use time::OffsetDateTime;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::board::board_json;
use super::model::{
    ErrorBody, FormErrors, IdParams, ListServersParams, LocationRequest, LogShipping,
    PlacementInfo, ServerDetail, ServerList, ServerSummary, StringMap,
};
use super::{ApiError, AppState, JsonBody, Path, Query, SignedIn};
use crate::events::{self, Event, Subject, SubjectType};
use crate::fleet::{Board, Filters, Host};
use crate::form::FieldErrors;
use crate::{join, servers, store};

pub mod recent;

/// The longest search kept, in characters.
const MAX_QUERY: usize = 100;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_servers))
        .routes(routes!(get_server))
        .routes(routes!(update_server_location))
        .routes(routes!(recent::list_recent_deployments))
}

/// Every server, by name
#[utoipa::path(
    get,
    path = "/api/servers",
    operation_id = "listServers",
    params(ListServersParams),
    responses(
        (status = 200, description = "The servers.", body = ServerList),
    )
)]
async fn list_servers(
    State(state): State<AppState>,
    Query(params): Query<ListServersParams>,
) -> Result<Json<ServerList>, ApiError> {
    let query = search(&params.q).to_lowercase();
    let mut db = state.store.read().begin().await?;
    let fleet = Fleet::load(&mut db, store::now()).await?;
    let servers = fleet
        .hosts()
        .filter(|h| {
            query.is_empty()
                || h.server.name.to_lowercase().contains(&query)
                || h.server.hostname.to_lowercase().contains(&query)
        })
        .filter(|h| !params.silent || !h.reporting || h.stale)
        .map(|h| fleet.summary(h))
        .collect();
    Ok(Json(ServerList { servers }))
}

/// One server, what runs on it, and its cells
#[utoipa::path(
    get,
    path = "/api/servers/{id}",
    operation_id = "getServer",
    params(IdParams),
    responses(
        (status = 200, description = "The server.", body = ServerDetail),
        (status = 404, description = "No such server.", body = ErrorBody),
    )
)]
async fn get_server(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ServerDetail>, ApiError> {
    let now = store::now();
    let mut db = state.store.read().begin().await?;
    let server = servers::get(&mut *db, id)
        .await?
        .filter(|server| server.deleted_at.is_none())
        .ok_or_else(|| ApiError::not_found("server"))?;
    // What runs now: every running container, else the newest stopped one
    // per service. A container that never said when it started is
    // the oldest.
    let rows = sqlx::query_as::<_, PlacementRow>(
        "SELECT p.id, p.service_id, p.container_id, p.name, p.kind, p.service, p.image,
           p.version, p.state, p.health, p.started_at, p.deployment_id
         FROM placements p
         WHERE p.server_id = $1 AND (p.state = 'running' OR NOT EXISTS (
           SELECT 1 FROM placements newer
           WHERE newer.server_id = p.server_id AND newer.kind = p.kind
             AND newer.service IS NOT DISTINCT FROM p.service AND newer.id != p.id
             AND (newer.state = 'running'
               OR COALESCE(newer.started_at, '-infinity') > COALESCE(p.started_at, '-infinity')
               OR (COALESCE(newer.started_at, '-infinity') = COALESCE(p.started_at, '-infinity')
                 AND newer.id > p.id))))
         ORDER BY p.service, p.name",
    )
    .bind(id)
    .fetch_all(&mut *db)
    .await?;
    let filters = Filters {
        server_id: Some(id),
        group: "none".to_owned(),
        ..Filters::default()
    };
    let board = Board::load(&mut db, filters, now)
        .await
        .map_err(ApiError::internal)?;
    drop(db);

    let mut running = 0;
    let placements = rows
        .into_iter()
        .map(|p| {
            if p.state.as_deref() == Some("running") {
                running += 1;
            }
            PlacementInfo {
                service_id: p.service_id.filter(|sid| board.apps.contains_key(sid)),
                container_id: p.container_id,
                deployment_id: p.deployment_id,
                id: p.id,
                name: p.name,
                kind: p.kind,
                service: p.service,
                image: p.image,
                version: p.version,
                state: p.state,
                health: p.health,
                started_at: p.started_at,
            }
        })
        .collect();
    let stray = board.stray_counts().get(&id).copied().unwrap_or_default();
    let tailnet_name = server.tailnet_name.clone();
    let tailnet_ip = server.tailnet_ip.clone();
    let subnet = server.node_index.map(join::subnet);
    let subnet_routed = server.subnet_routed.filter(|_| subnet.is_some());
    let log_shipping = log_shipping(&server);
    Ok(Json(ServerDetail {
        server: summary(&Host::new(server, now), running, stray),
        placements,
        board: board_json(&board),
        tailnet_name,
        tailnet_ip,
        subnet,
        subnet_routed,
        log_shipping,
    }))
}

/// How the server's logs are shipping, as its agent last reported; `None`
/// before it has said.
fn log_shipping(server: &servers::Server) -> Option<LogShipping> {
    let health = server.collect_health.as_ref()?;
    let mut sources =
        serde_json::from_value::<BTreeMap<String, SourceHealth>>(health.0.clone())
            .inspect_err(|err| {
                tracing::warn!(server_id = %server.id, error = %err, "read a server's collection health");
            })
            .ok()?;
    let logs = sources.remove(Table::Logs.as_str())?;
    Some(LogShipping {
        last_batch_at: logs.last_batch_at,
        rows_dropped_1h: i64::try_from(logs.rows_dropped_1h).unwrap_or(i64::MAX),
        last_error: Some(logs.last_error).filter(|e| !e.is_empty()),
    })
}

/// A placement as `get_server` reads it.
#[derive(sqlx::FromRow)]
struct PlacementRow {
    id: Uuid,
    service_id: Option<Uuid>,
    container_id: String,
    name: String,
    kind: String,
    service: Option<String>,
    image: Option<String>,
    version: Option<String>,
    state: Option<String>,
    health: Option<String>,
    started_at: Option<OffsetDateTime>,
    deployment_id: Option<Uuid>,
}

/// Place a server on the map; null latitude and longitude take it off
#[utoipa::path(
    put,
    path = "/api/servers/{id}/location",
    operation_id = "updateServerLocation",
    params(IdParams),
    request_body = LocationRequest,
    responses(
        (status = 204, description = "Saved."),
        (status = 404, description = "No such server.", body = ErrorBody),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn update_server_location(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<LocationRequest>,
) -> Result<StatusCode, ApiError> {
    let mut errors = FieldErrors::new();
    for (key, sent) in [
        ("latitude", body.latitude.is_sent()),
        ("longitude", body.longitude.is_sent()),
    ] {
        if !sent {
            errors.add(key, "is required");
        }
    }
    if !errors.is_empty() {
        return Err(errors.into());
    }
    let (latitude, longitude) = (body.latitude.into_value(), body.longitude.into_value());
    check_coordinates(&mut errors, latitude, longitude);
    errors.into_result()?;

    let now = store::now();
    let mut tx = state.store.write().await?;
    let server = servers::get(&mut *tx, id)
        .await?
        .filter(|server| server.deleted_at.is_none())
        .ok_or_else(|| ApiError::not_found("server"))?;
    sqlx::query("UPDATE servers SET latitude = $1, longitude = $2, updated_at = $3 WHERE id = $4")
        .bind(latitude)
        .bind(longitude)
        .bind(now)
        .bind(id)
        .execute(&mut *tx)
        .await?;
    events::record(
        &mut *tx,
        Event {
            action: "server.located",
            actor: Some(signed_in.user.id),
            subject: Some(Subject {
                kind: SubjectType::Server,
                id,
            }),
            details: events::summary(format!("Placed {} on the map", server.name)),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Adds what is wrong with a place on the map to `errors`: each coordinate in
/// range, and both or neither, never half a place.
pub(super) fn check_coordinates(
    errors: &mut FieldErrors,
    latitude: Option<f64>,
    longitude: Option<f64>,
) {
    if latitude.is_some_and(|v| !(-90.0..=90.0).contains(&v)) {
        errors.add("latitude", "must be in -90..90");
    }
    if longitude.is_some_and(|v| !(-180.0..=180.0).contains(&v)) {
        errors.add("longitude", "must be in -180..180");
    }
    match (latitude, longitude) {
        (Some(_), None) => errors.add("longitude", "is required with a latitude"),
        (None, Some(_)) => errors.add("latitude", "is required with a longitude"),
        _ => {}
    }
}

/// A search as typed: trimmed, and its first [`MAX_QUERY`] characters.
fn search(q: &str) -> &str {
    let q = q.trim();
    q.char_indices()
        .nth(MAX_QUERY)
        .map_or(q, |(at, _)| &q[..at])
}

/// Every server with what its summary counts: the board of the whole fleet
/// (its stray cells), and the containers running on each.
pub(super) struct Fleet {
    board: Board,
    running: HashMap<Uuid, usize>,
    stray: HashMap<Uuid, usize>,
}

impl Fleet {
    /// Reads it. Pass a read transaction.
    pub(super) async fn load(db: &mut PgConnection, now: OffsetDateTime) -> Result<Self, ApiError> {
        let running = sqlx::query_as::<_, (Uuid, i64)>(
            "SELECT server_id, COUNT(*) AS running FROM placements
             WHERE state = 'running' GROUP BY server_id",
        )
        .fetch_all(&mut *db)
        .await?
        .into_iter()
        .map(|(server_id, running)| (server_id, usize::try_from(running).unwrap_or_default()))
        .collect();
        let filters = Filters {
            group: "none".to_owned(),
            ..Filters::default()
        };
        let board = Board::load(db, filters, now)
            .await
            .map_err(ApiError::internal)?;
        let stray = board.stray_counts();
        Ok(Self {
            board,
            running,
            stray,
        })
    }

    /// Every server not deleted, by name then id.
    pub(super) fn hosts(&self) -> impl Iterator<Item = &Host> {
        let mut hosts: Vec<&Host> = self.board.servers.values().collect();
        hosts.sort_by(|a, b| a.name().cmp(b.name()).then(a.id().cmp(&b.id())));
        hosts.into_iter()
    }

    pub(super) fn summary(&self, host: &Host) -> ServerSummary {
        let count = |counts: &HashMap<Uuid, usize>| counts.get(&host.id()).copied();
        summary(
            host,
            count(&self.running).unwrap_or_default(),
            count(&self.stray).unwrap_or_default(),
        )
    }
}

fn summary(host: &Host, running: usize, stray: usize) -> ServerSummary {
    let server = &host.server;
    ServerSummary {
        roles: server.roles.iter().map(|r| r.as_str().to_owned()).collect(),
        running,
        stray,
        id: server.id,
        name: server.name.clone(),
        short_name: server.short_name().to_owned(),
        hostname: server.hostname.clone(),
        labels: StringMap(server.labels.0.clone()),
        latitude: server.latitude,
        longitude: server.longitude,
        agent_version: server.agent_version.clone(),
        interval_seconds: server.interval_seconds,
        last_seen_at: server.last_seen_at,
        reporting: host.reporting,
        stale: host.stale,
        live_node: server.is_live_node(),
    }
}
