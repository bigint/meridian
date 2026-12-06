//! A service's volume on its way from one node to another (see
//! `placement::Move`): the node it moves off `PUT`s its volume's archive to
//! `/agent/volumes/<deployment>`, kept here as a file until the move is
//! over, and the node it moves to `GET`s it. A node that can't send it
//! `POST`s why to `/agent/volumes/<deployment>/failed`, which fails the
//! deployment, so the service runs on the old node again.

use std::path::PathBuf;
use uuid::Uuid;

use axum::Router;
use axum::body::Body;
use axum::extract::{Path, State};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use axum::routing::{post, put};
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

/// The most of a failure's reason Meridian reads.
const MAX_REASON: usize = 4 << 10;

/// `PUT` and `GET /agent/volumes/{id}`, `POST /agent/volumes/{id}/failed`.
pub fn routes() -> Router<AppState> {
    Router::new()
        .route(&format!("{VOLUMES_PATH}/{{id}}"), put(upload).get(download))
        .route(&format!("{VOLUMES_PATH}/{{id}}/failed"), post(failed))
}

/// Where moves' volumes are kept while they move.
fn dir() -> PathBuf {
    std::env::temp_dir().join("meridian-volumes")
}

/// The archive of the volume deployment `id` moves.
fn path(id: Uuid) -> PathBuf {
    dir().join(format!("{id}.tar"))
}

/// Whether the volume deployment `id` moves is here, all of it.
pub async fn ready(id: Uuid) -> bool {
    tokio::fs::try_exists(path(id)).await.unwrap_or(false)
}

/// The server whose agent token `headers` carry, and the move deployment
/// `id` makes, with its service; a refusal when there is no such server or
/// move.
async fn caller(
    store: &Store,
    headers: &HeaderMap,
    id: &str,
) -> Result<(Server, Uuid, Move, Targets), Response> {
    let server = match join::server_for(headers, store).await {
        Ok(Some(server)) => server,
        Ok(None) => return Err(StatusCode::UNAUTHORIZED.into_response()),
        Err(err) => return Err(broke("volumes: token check failed", &err)),
    };
    let not_moving = || refuse(StatusCode::NOT_FOUND, "No such move.");
    let Ok(id) = id.parse::<Uuid>() else {
        return Err(not_moving());
    };
    let targets = match store.read().acquire().await {
        Ok(mut conn) => Targets::load(&mut conn).await,
        Err(err) => Err(err),
    };
    let targets = targets.map_err(|err| broke("volumes: targets", &err))?;
    let Some((service, m)) = targets.move_of(id).map(|(s, m)| (s, m.clone())) else {
        return Err(not_moving());
    };
    Ok((server, service, m, targets))
}

/// Keeps the volume's archive the node it moves off sends: 204, or 403
/// for any other node.
async fn upload(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    body: Body,
) -> Response {
    let (server, _, m, _) = match caller(&state.store, &headers, &id).await {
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
    tracing::info!(deployment = %m.deployment, server_id = %server.id, "volumes: arrived");
    state.changed();
    StatusCode::NO_CONTENT.into_response()
}

/// Writes `body` to `part`, all of it.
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

/// The volume's archive, for the node it moves to: 404 until it arrived,
/// 403 for any other node.
async fn download(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Response {
    let (server, service, m, targets) = match caller(&state.store, &headers, &id).await {
        Ok(found) => found,
        Err(refused) => return refused,
    };
    if !targets.runs(service, server.id) {
        return refuse(
            StatusCode::FORBIDDEN,
            "The service doesn't move to this server.",
        );
    }
    let file = match tokio::fs::File::open(path(m.deployment)).await {
        Ok(file) => file,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => {
            return refuse(StatusCode::NOT_FOUND, "The volume hasn't arrived yet.");
        }
        Err(err) => return broke("volumes: open", &err),
    };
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

/// Fails the move, with why the node it moves off couldn't send its volume:
/// the service runs there again. 204, or 403 for any other node.
async fn failed(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    body: Body,
) -> Response {
    let (server, _, m, _) = match caller(&state.store, &headers, &id).await {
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
    state.changed();
    StatusCode::NO_CONTENT.into_response()
}

/// Deletes the archives of moves that are over: their deployment is no
/// longer deploying. Whatever fails is only logged.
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
    for (file, id) in files {
        if id.is_some_and(|id| deploying.contains(&id)) {
            continue;
        }
        if let Err(err) = tokio::fs::remove_file(&file).await {
            tracing::warn!(file = %file.display(), error = report(&err), "volumes: delete");
        }
    }
}
