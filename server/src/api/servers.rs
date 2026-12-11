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
    BuildsRequest, EdgeRequest, IdParams, LocationRequest, LogShipping, RegionInfo, RegionRequest,
    ServerDetail, ServerList, ServerSummary, StringMap,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::fleet::{Board, Filters, Host};
use crate::form::FieldErrors;
use crate::placement::Targets;
use crate::store::Presence;
use crate::{join, placement, regions, servers, store};

pub mod recent;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/regions", get(list_regions))
        .route("/api/servers", get(list_servers))
        .route("/api/servers/{id}", get(get_server))
        .route("/api/servers/{id}/location", put(update_server_location))
        .route("/api/servers/{id}/region", put(update_server_region))
        .route("/api/servers/{id}/edge", put(update_server_edge))
        .route("/api/servers/{id}/builds", put(update_server_builds))
        .route("/api/deployments", get(recent::list_recent_deployments))
}

/// Every region, with how many live servers it has
async fn list_regions(State(state): State<AppState>) -> Result<Json<Vec<RegionInfo>>, ApiError> {
    let live = servers::live_nodes(state.store.read()).await?;
    let regions = regions::ALL
        .iter()
        .map(|region| RegionInfo {
            code: region.code.to_owned(),
            name: region.name.to_owned(),
            city: region.city.to_owned(),
            country: region.country.to_owned(),
            live_servers: live
                .iter()
                .filter(|server| server.region() == Some(region.code))
                .count(),
        })
        .collect();
    Ok(Json(regions))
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

/// One server and its cells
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
    let running = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM placements WHERE server_id = $1 AND state = 'running'",
    )
    .bind(id)
    .fetch_one(&mut *db)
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

    let stray = board.stray_counts().get(&id).copied().unwrap_or_default();
    let private_address = server.private_address.clone();
    let subnet = server.node_index.map(join::subnet);
    let log_shipping = log_shipping(&server);
    Ok(Json(ServerDetail {
        server: summary(
            &Host::new(server, now),
            usize::try_from(running).unwrap_or_default(),
            stray,
        ),
        board: server_board_json(&board),
        private_address,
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
    // A server with no region yet starts in the nearest one.
    if let (Some(latitude), Some(longitude)) = (latitude, longitude) {
        sqlx::query("UPDATE servers SET region = $1 WHERE id = $2 AND region IS NULL")
            .bind(regions::nearest(latitude, longitude).code)
            .bind(id)
            .execute(&mut *tx)
            .await?;
    }
    tx.commit().await?;
    state.changed(state.server_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

/// Put a server in a region; copies on it that the region no longer holds move at the next placement pass
async fn update_server_region(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<RegionRequest>,
) -> Result<StatusCode, ApiError> {
    let Some(region) = regions::get(&body.region) else {
        return Err(FieldErrors::one("region", "Pick a region.").into());
    };
    let mut tx = state.store.write().await?;
    let changed = sqlx::query(
        "UPDATE servers SET region = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL",
    )
    .bind(region.code)
    .bind(store::now())
    .bind(id)
    .execute(&mut *tx)
    .await?
    .rows_affected();
    if changed == 0 {
        return Err(ApiError::not_found("server"));
    }
    tx.commit().await?;
    placement::repin(&state.store, store::now(), state.started)
        .await
        .map_err(ApiError::internal)?;
    state.changed(state.server_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

/// Turn public traffic on or off for a node: an edge runs the world tunnel's connector when the connector limit allows, and gets the public routes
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

/// Set how many builds a builder runs at once
async fn update_server_builds(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<BuildsRequest>,
) -> Result<StatusCode, ApiError> {
    if body.build_concurrency < 1 {
        return Err(FieldErrors::one("build_concurrency", "must be 1 or more").into());
    }
    let mut tx = state.store.write().await?;
    let changed = sqlx::query(
        "UPDATE servers SET build_concurrency = $1, updated_at = $2
         WHERE id = $3 AND deleted_at IS NULL",
    )
    .bind(body.build_concurrency)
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
        build_concurrency: server.build_concurrency,
        region: server.region.clone(),
    }
}
