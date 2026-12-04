//! Owned by server-fleet: adding and removing servers.
//!
//! - `POST /api/join-tokens` (createJoinToken): `join::valid_added_roles`,
//!   `join::create_token`, and the install line.
//! - `DELETE /api/servers/{id}` (deleteServer): `join::delete`.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{ErrorBody, FormErrors, IdParams, JoinRole, JoinTokenCreated, JoinTokenInput};
use super::{ApiError, AppState, JsonBody, Path};
use crate::config::Config;
use crate::form::FieldErrors;
use crate::join::{self, JoinError};
use crate::report::report;
use crate::servers::Role;
use crate::store;

/// Where the install script comes from, before its tag.
const INSTALL_SCRIPT: &str = "https://raw.githubusercontent.com/bigint/meridian";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(create_join_token))
        .routes(routes!(delete_server))
}

/// A one-time token and the line that joins a server with it
#[utoipa::path(
    post,
    path = "/api/join-tokens",
    operation_id = "createJoinToken",
    request_body = JoinTokenInput,
    responses(
        (status = 201, description = "Created; the command is shown once.", body = JoinTokenCreated),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn create_join_token(
    State(state): State<AppState>,
    JsonBody(body): JsonBody<JoinTokenInput>,
) -> Result<(StatusCode, Json<JoinTokenCreated>), ApiError> {
    let words: Vec<&str> = body
        .roles
        .iter()
        .map(|r| match r {
            JoinRole::Builder => Role::Builder.as_str(),
            JoinRole::Node => Role::Node.as_str(),
        })
        .collect();
    let roles =
        join::valid_added_roles(&words).map_err(|e| FieldErrors::one("roles", e.to_string()))?;
    let now = store::now();
    let token = join::create_token(&state.store, &roles, now)
        .await
        .map_err(ApiError::internal)?;
    Ok((
        StatusCode::CREATED,
        Json(JoinTokenCreated {
            command: join_line(&state.config, &words, &token),
            expires_at: now + join::TOKEN_TTL,
        }),
    ))
}

/// The copy-paste command that installs and joins a server: this release's
/// `install.sh` (main's in development), and Meridian's certificate pin when
/// it has one.
fn join_line(config: &Config, roles: &[&str], token: &str) -> String {
    let tag = match config.version.as_str() {
        "" | "dev" => "main",
        version => version,
    };
    let url = config.url.as_str().trim_end_matches('/');
    let mut line = format!(
        "curl -fsSL {INSTALL_SCRIPT}/{tag}/install.sh | sh -s -- --role {} --join {url} --token {token}",
        roles.join(","),
    );
    if tag != "main" {
        line.push_str(" --version ");
        line.push_str(tag);
    }
    if !config.pin.is_empty() {
        line.push_str(" --pin ");
        line.push_str(&config.pin);
    }
    line
}

/// Remove a server; its tokens stop working and it leaves the mesh
#[utoipa::path(
    delete,
    path = "/api/servers/{id}",
    operation_id = "deleteServer",
    params(IdParams),
    responses(
        (status = 204, description = "Removed."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "No such server.", body = ErrorBody),
    )
)]
async fn delete_server(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    match join::delete(&state.store, id, now).await {
        Ok(()) => {}
        Err(JoinError::NotFound) => {
            return Err(ApiError::message(StatusCode::NOT_FOUND, "No such server."));
        }
        Err(e) => return Err(ApiError::internal(e)),
    }
    // The agent lines that authenticated with the tokens the delete just
    // revoked hang up now, not at their next recheck. The server is gone
    // either way, so a failure here only waits for that recheck.
    let at = now.unix_timestamp();
    match sqlx::query_scalar!(
        "SELECT id FROM agent_tokens WHERE server_id = ? AND revoked_at = ?",
        id,
        at
    )
    .fetch_all(state.store.read())
    .await
    {
        Ok(revoked) => {
            for token in revoked {
                state.live.disconnect_token(token);
            }
        }
        Err(e) => {
            tracing::warn!(server_id = id, error = %report(&e), "delete server: find its tokens");
        }
    }
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
