//! A node that can't send a volume fails the deployment, so the service runs on the old node again.

use std::path::PathBuf;
use std::sync::Arc;
use uuid::Uuid;

use axum::Router;
use axum::body::Body;
use axum::extract::{Path, State};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post, put};
use futures_util::StreamExt as _;
use meridian_proto::node::VOLUMES_PATH;
use meridian_proto::runtime::report;
use serde::Deserialize;
use tokio::io::AsyncWriteExt as _;
use tokio_util::io::ReaderStream;

use super::{failed as broke, refuse};
use crate::api::AppState;
use crate::deployments::{self, Status};
use crate::join;
use crate::placement::{Move, Targets};
use crate::servers::Server;
use crate::store::{self, Store};

const MAX_REASON: usize = 4 << 10;

/// Where another replica fetches a volume this one keeps.
const PEER_VOLUMES: &str = "/agent/peer/volumes";
/// A big volume takes a while to pass from one replica to another.
const PEER_TIMEOUT: std::time::Duration = std::time::Duration::from_hours(1);

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(&format!("{VOLUMES_PATH}/{{id}}"), put(upload).get(download))
        .route(&format!("{VOLUMES_PATH}/{{id}}/failed"), post(failed))
        .route(&format!("{PEER_VOLUMES}/{{id}}"), get(to_peer))
}

fn dir() -> PathBuf {
    std::env::temp_dir().join("meridian-volumes")
}

fn path(id: Uuid) -> PathBuf {
    dir().join(format!("{id}.tar"))
}

/// Whether the volume of the move has arrived at any live replica.
pub async fn ready(store: &Store, id: Uuid) -> bool {
    if tokio::fs::try_exists(path(id)).await.unwrap_or(false) {
        return true;
    }
    holder(store, id).await.is_some()
}

/// The live replica that keeps the volume of the move, and where its peers reach it.
async fn holder(store: &Store, id: Uuid) -> Option<(Uuid, String)> {
    let found = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT replicas.id, replicas.url FROM volume_archives
           JOIN replicas ON replicas.id = volume_archives.replica_id
         WHERE volume_archives.deployment_id = $1 AND replicas.seen_at > now() - interval '1 minute'",
    )
    .bind(id)
    .fetch_optional(store.read())
    .await;
    found.unwrap_or_else(|err| {
        tracing::warn!(deployment = %id, error = report(&err), "volumes: look for a kept volume");
        None
    })
}

async fn caller(
    state: &AppState,
    headers: &HeaderMap,
    id: &str,
) -> Result<(Server, Uuid, Move, Arc<Targets>), Response> {
    let server = match join::server_for(headers, &state.store).await {
        Ok(Some(server)) => server,
        Ok(None) => return Err(StatusCode::UNAUTHORIZED.into_response()),
        Err(err) => return Err(broke("volumes: token check failed", &err)),
    };
    let not_moving = || refuse(StatusCode::NOT_FOUND, "No such move.");
    let Ok(id) = id.parse::<Uuid>() else {
        return Err(not_moving());
    };
    let targets = state.world.now().targets.clone();
    let Some((service, m)) = targets.move_of(id).map(|(s, m)| (s, m.clone())) else {
        return Err(not_moving());
    };
    Ok((server, service, m, targets))
}

async fn upload(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    body: Body,
) -> Response {
    let (server, service, m, _) = match caller(&state, &headers, &id).await {
        Ok(found) => found,
        Err(refused) => return refused,
    };
    if m.from != server.id {
        return refuse(
            StatusCode::FORBIDDEN,
            "The service doesn't move off this server.",
        );
    }
    let done = path(m.deployment);
    let part = done.with_extension("tar.part");
    if let Err(err) = keep(body, &part).await {
        let _ = tokio::fs::remove_file(&part).await;
        tracing::warn!(deployment = %m.deployment, error = report(&err), "volumes: upload");
        return refuse(StatusCode::BAD_REQUEST, "The volume didn't arrive whole.");
    }
    if let Err(err) = tokio::fs::rename(&part, &done).await {
        return broke("volumes: keep", &err);
    }
    let noted = sqlx::query(
        "INSERT INTO volume_archives (deployment_id, replica_id, at) VALUES ($1, $2, now())
         ON CONFLICT (deployment_id) DO UPDATE SET replica_id = excluded.replica_id, at = excluded.at",
    )
    .bind(m.deployment)
    .bind(state.live.replica())
    .execute(state.store.notes())
    .await;
    if let Err(err) = noted {
        return broke("volumes: note where it is kept", &err);
    }
    tracing::info!(deployment = %m.deployment, server_id = %server.id, "volumes: arrived");
    state.changed(state.deployment_topics(m.deployment, service));
    // The new node's unit waits on this.
    state.world.nudge();
    StatusCode::NO_CONTENT.into_response()
}

async fn keep(body: Body, part: &std::path::Path) -> std::io::Result<()> {
    tokio::fs::create_dir_all(dir()).await?;
    let mut file = tokio::fs::File::create(part).await?;
    let mut stream = body.into_data_stream();
    while let Some(chunk) = stream.next().await {
        file.write_all(&chunk.map_err(std::io::Error::other)?)
            .await?;
    }
    file.sync_all().await
}

async fn download(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Response {
    let (server, service, m, targets) = match caller(&state, &headers, &id).await {
        Ok(found) => found,
        Err(refused) => return refused,
    };
    if !targets.runs(service, server.id) {
        return refuse(
            StatusCode::FORBIDDEN,
            "The service doesn't move to this server.",
        );
    }
    match tokio::fs::File::open(path(m.deployment)).await {
        Ok(file) => send(file).await,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => {
            from_peer(&state, m.deployment).await
        }
        Err(err) => broke("volumes: open", &err),
    }
}

/// Kept by another replica: fetched from it as the node takes it.
async fn from_peer(state: &AppState, id: Uuid) -> Response {
    let not_yet = || refuse(StatusCode::NOT_FOUND, "The volume hasn't arrived yet.");
    let Some((replica, url)) = holder(&state.store, id).await else {
        return not_yet();
    };
    if replica == state.live.replica() {
        return not_yet();
    }
    let fetched = state
        .http
        .get(format!("{url}{PEER_VOLUMES}/{id}"))
        .header(header::AUTHORIZATION, state.live.peer_bearer())
        .timeout(PEER_TIMEOUT)
        .send()
        .await
        .and_then(reqwest::Response::error_for_status);
    let fetched = match fetched {
        Ok(fetched) => fetched,
        Err(err) => {
            tracing::warn!(deployment = %id, error = report(&err), "volumes: fetch from the replica that keeps it");
            return not_yet();
        }
    };
    let length = fetched.content_length();
    let mut response = (
        [(header::CONTENT_TYPE, "application/x-tar")],
        Body::from_stream(fetched.bytes_stream()),
    )
        .into_response();
    if let Some(length) = length {
        response
            .headers_mut()
            .insert(header::CONTENT_LENGTH, header::HeaderValue::from(length));
    }
    response
}

/// For another replica whose node takes a volume this one keeps.
async fn to_peer(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<Uuid>,
) -> Response {
    if !state.live.is_peer(&headers) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    match tokio::fs::File::open(path(id)).await {
        Ok(file) => send(file).await,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => {
            refuse(StatusCode::NOT_FOUND, "The volume isn't kept here.")
        }
        Err(err) => broke("volumes: open", &err),
    }
}

async fn send(file: tokio::fs::File) -> Response {
    let length = file.metadata().await.map(|meta| meta.len());
    let mut response = (
        [(header::CONTENT_TYPE, "application/x-tar")],
        Body::from_stream(ReaderStream::new(file)),
    )
        .into_response();
    if let Ok(length) = length {
        response
            .headers_mut()
            .insert(header::CONTENT_LENGTH, header::HeaderValue::from(length));
    }
    response
}

#[derive(Deserialize)]
struct Failure {
    error: String,
}

async fn failed(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    body: Body,
) -> Response {
    let (server, service, m, _) = match caller(&state, &headers, &id).await {
        Ok(found) => found,
        Err(refused) => return refused,
    };
    if m.from != server.id {
        return refuse(
            StatusCode::FORBIDDEN,
            "The service doesn't move off this server.",
        );
    }
    let body = axum::body::to_bytes(body, MAX_REASON)
        .await
        .unwrap_or_default();
    let why = serde_json::from_slice::<Failure>(&body).map_or_else(|_| String::new(), |f| f.error);
    let why = if why.trim().is_empty() {
        "it didn't say why"
    } else {
        why.trim()
    };
    let error = format!("On {}: couldn't send its volume: {why}", server.name);
    let failing = async {
        let mut tx = state.store.write().await?;
        let deploying = deployments::get(&mut *tx, m.deployment)
            .await?
            .is_some_and(|d| d.status == Status::Deploying);
        if deploying {
            deployments::set_status(
                &mut *tx,
                m.deployment,
                Status::Failed,
                Some(&error),
                store::now(),
            )
            .await?;
        }
        tx.commit().await
    };
    if let Err(err) = failing.await {
        return broke("volumes: fail", &err);
    }
    tracing::warn!(deployment = %m.deployment, "volumes: {error}");
    state.changed(state.deployment_topics(m.deployment, service));
    StatusCode::NO_CONTENT.into_response()
}

pub async fn sweep(store: &Store) {
    let mut entries = match tokio::fs::read_dir(dir()).await {
        Ok(entries) => entries,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => return,
        Err(err) => {
            tracing::warn!(
                error = report(&err),
                "volumes: look for moves that are over"
            );
            return;
        }
    };
    let mut files = Vec::new();
    while let Ok(Some(entry)) = entries.next_entry().await {
        let name = entry.file_name();
        let id = name
            .to_str()
            .and_then(|name| name.split('.').next())
            .and_then(|id| id.parse::<Uuid>().ok());
        files.push((entry.path(), id));
    }
    if files.is_empty() {
        return;
    }
    let ids: Vec<Uuid> = files.iter().filter_map(|(_, id)| *id).collect();
    let deploying = match sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM deployments WHERE id = ANY($1) AND status = 'deploying'",
    )
    .bind(&ids)
    .fetch_all(store.read())
    .await
    {
        Ok(deploying) => deploying,
        Err(err) => {
            tracing::warn!(
                error = report(&err),
                "volumes: look for moves that are over"
            );
            return;
        }
    };
    let over: Vec<Uuid> = ids
        .iter()
        .filter(|id| !deploying.contains(id))
        .copied()
        .collect();
    if let Err(err) = sqlx::query("DELETE FROM volume_archives WHERE deployment_id = ANY($1)")
        .bind(&over)
        .execute(store.notes())
        .await
    {
        tracing::warn!(error = report(&err), "volumes: forget moves that are over");
    }
    for (file, id) in files {
        if id.is_some_and(|id| deploying.contains(&id)) {
            continue;
        }
        if let Err(err) = tokio::fs::remove_file(&file).await {
            tracing::warn!(file = %file.display(), error = report(&err), "volumes: delete");
        }
    }
}
