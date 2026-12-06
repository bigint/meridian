//! `GET /agent/builds/{id}/source`: the commit's tarball, streamed from
//! GitHub, so the builder never holds a GitHub token.

use axum::body::Body;
use axum::extract::{Path, State};
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use meridian_proto::build::SOURCE_CONTENT_TYPE;

use super::{Builder, claimed, refuse};
use crate::api::AppState;
use crate::deployments::Status;

pub(super) async fn source(
    State(state): State<AppState>,
    builder: Builder,
    Path(id): Path<String>,
) -> Response {
    let d = match claimed(&state, &builder, &id).await {
        Ok(d) => d,
        Err(refused) => return refused,
    };
    if d.status != Status::Building {
        return refuse(
            StatusCode::CONFLICT,
            &format!("This build is {}.", d.status),
        );
    }
    let (Some((repo, _)), Some(commit)) = (d.settings.source.branch(), d.commit_sha.as_deref())
    else {
        return refuse(StatusCode::CONFLICT, "This build has no commit to fetch.");
    };
    match state.git.tarball(repo, commit).await {
        Ok(tarball) => (
            [(header::CONTENT_TYPE, SOURCE_CONTENT_TYPE)],
            Body::from_stream(tarball.bytes_stream()),
        )
            .into_response(),
        Err(err) => {
            tracing::warn!(deployment = %d.id, repo, error = %err, "builds: source");
            refuse(StatusCode::BAD_GATEWAY, &err.message)
        }
    }
}
