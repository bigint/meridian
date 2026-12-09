use std::collections::{BTreeMap, HashMap};
use uuid::Uuid;

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{get, put};
use meridian_proto::agent::telemetry::{SourceHealth, Table};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::board::server_board_json;
use super::model::{
    EdgeRequest, IdParams, LocationRequest, LogShipping, PlacementInfo, ServerDetail, ServerList,
    ServerSummary, StringMap,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::fleet::{Board, Filters, Host};
use crate::form::FieldErrors;
use crate::placement::Targets;
use crate::store::Presence;
use crate::{join, servers, store};

pub mod recent;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/servers", get(list_servers))
        .route("/api/servers/{id}", get(get_server))
        .route("/api/servers/{id}/location", put(update_server_location))
        .route("/api/servers/{id}/edge", put(update_server_edge))
        .route("/api/deployments", get(recent::list_recent_deployments))
}

/// Every server, by name
async fn list_servers(State(state): State<AppState>) -> Result<Json<ServerList>, ApiError> {
    let mut db = state.store.read().begin().await?;
    let world = state.world.now();
    let fleet = Fleet::load(
        &mut db,
        state.store.presence(),
        &world.targets,
        store::now(),
    )
    .await?;
    let servers = fleet.hosts().map(|h| fleet.summary(h)).collect();
    Ok(Json(ServerList { servers }))
}

/// One server, what runs on it, and its cells
async fn get_server(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ServerDetail>, ApiError> {
    let now = store::now();
    let mut db = state.store.read().begin().await?;
    let mut server = servers::get(&mut *db, id)
        .await?
        .filter(|server| server.deleted_at.is_none())
        .ok_or_else(|| ApiError::not_found("server"))?;
    state.store.presence().overlay(&mut server);
    // Every running container, else the newest stopped one per service; one with no start time is the oldest.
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
        ..Filters::default()
    };
    let world = state.world.now();
    let board = Board::load(
        &mut db,
        state.store.presence(),
        &world.targets,
        filters,
        now,
    )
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
    let mesh_address = server.mesh_address().map(|ip| ip.to_string());
    let endpoint = server.endpoint.clone();
    let lan_address = server.lan_address.clone();
    let subnet = server.node_index.map(join::subnet);
    let log_shipping = log_shipping(&server);
    Ok(Json(ServerDetail {
        server: summary(&Host::new(server, now), running, stray),
        placements,
        board: server_board_json(&board),
        mesh_address,
        endpoint,
        lan_address,
        subnet,
        log_shipping,
    }))
}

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
        last_error: logs.last_error,
    })
}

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
async fn update_server_location(
    State(state): State<AppState>,
    _: SignedIn,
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
    servers::get(&mut *tx, id)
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
    tx.commit().await?;
    state.changed(state.server_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

/// Turn public traffic on or off for a node: an edge runs its region's tunnel connector
async fn update_server_edge(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<EdgeRequest>,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    if !body.edge {
        let others: bool = sqlx::query_scalar(
            "SELECT EXISTS (SELECT 1 FROM servers
               WHERE edge AND deleted_at IS NULL AND node_index IS NOT NULL AND id <> $1)",
        )
        .bind(id)
        .fetch_one(&mut *tx)
        .await?;
        if !others {
            return Err(ApiError::message(
                StatusCode::CONFLICT,
                "This is the only edge server, so the public domains would stop answering: turn edge on for another server first",
            ));
        }
    }
    let changed = sqlx::query(
        "UPDATE servers SET edge = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL",
    )
    .bind(body.edge)
    .bind(store::now())
    .bind(id)
    .execute(&mut *tx)
    .await?
    .rows_affected();
    if changed == 0 {
        return Err(ApiError::not_found("server"));
    }
    tx.commit().await?;
    state.changed(state.server_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

/// Both coordinates or neither, never half a place.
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

pub(super) struct Fleet {
    board: Board,
    running: HashMap<Uuid, usize>,
    stray: HashMap<Uuid, usize>,
}

impl Fleet {
    /// Pass a read transaction.
    pub(super) async fn load(
        db: &mut PgConnection,
        presence: &Presence,
        targets: &Targets,
        now: OffsetDateTime,
    ) -> Result<Self, ApiError> {
        let running = sqlx::query_as::<_, (Uuid, i64)>(
            "SELECT server_id, COUNT(*) AS running FROM placements
             WHERE state = 'running' GROUP BY server_id",
        )
        .fetch_all(&mut *db)
        .await?
        .into_iter()
        .map(|(server_id, running)| (server_id, usize::try_from(running).unwrap_or_default()))
        .collect();
        let board = Board::load(db, presence, targets, Filters::default(), now)
            .await
            .map_err(ApiError::internal)?;
        let stray = board.stray_counts();
        Ok(Self {
            board,
            running,
            stray,
        })
    }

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
        edge: server.edge,
        region: server.region(),
    }
}
