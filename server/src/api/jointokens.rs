use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{delete, post};

use super::model::{IdParams, JoinRole, JoinTokenCreated, JoinTokenInput};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::config::Config;
use crate::form::FieldErrors;
use crate::join::{self, JoinError};
use crate::servers::Role;
use crate::store;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/join-tokens", post(create_join_token))
        .route("/api/servers/{id}", delete(delete_server))
}

/// A one-time token and the line that joins a server with it
async fn create_join_token(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(body): JsonBody<JoinTokenInput>,
) -> Result<(StatusCode, Json<JoinTokenCreated>), ApiError> {
    // The control server runs Meridian itself, so it is never added from the pages.
    let mut roles = Vec::with_capacity(body.roles.len());
    for role in body.roles {
        let role = match role {
            JoinRole::Builder => Role::Builder,
            JoinRole::Node => Role::Node,
        };
        if roles.contains(&role) {
            return Err(
                FieldErrors::one("roles", format!("{} is listed twice", role.as_str())).into(),
            );
        }
        roles.push(role);
    }
    if roles.is_empty() {
        return Err(FieldErrors::one("roles", "pick at least one role").into());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let token = join::create_token(&mut tx, &roles, now)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    Ok((
        StatusCode::CREATED,
        Json(JoinTokenCreated {
            command: join_line(&state.config, &roles, &token),
            expires_at: now + join::TOKEN_TTL,
        }),
    ))
}

/// `None` in development, where installs take main's `install.sh` and the latest images.
fn release(config: &Config) -> Option<&str> {
    Some(config.version.as_str()).filter(|v| *v != "dev")
}

/// The token goes in the environment, which only root can read, not in `sh`'s world-readable arguments.
fn join_line(config: &Config, roles: &[Role], token: &str) -> String {
    let release = release(config);
    let url = config.url.as_str().trim_end_matches('/');
    let script = match release {
        Some(release) => {
            format!("https://github.com/bigint/meridian/releases/download/{release}/install.sh")
        }
        None => "https://raw.githubusercontent.com/bigint/meridian/main/install.sh".to_owned(),
    };
    let mut line = format!(
        "curl -fsSL {script} | MERIDIAN_JOIN_TOKEN={token} sh -s -- --role {} --join {url}",
        roles
            .iter()
            .map(|r| r.as_str())
            .collect::<Vec<_>>()
            .join(","),
    );
    if let Some(release) = release {
        line.push_str(" --version ");
        line.push_str(release);
    }
    line
}

/// Remove a server; its tokens stop working and it gives up its node index
async fn delete_server(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let revoked = match join::delete(&mut tx, id, now).await {
        Ok(revoked) => revoked,
        Err(JoinError::NotFound) => {
            return Err(ApiError::not_found("server"));
        }
        Err(e) => return Err(ApiError::internal(e)),
    };
    tx.commit().await?;
    // Agent lines on the revoked tokens hang up now, not at their next recheck.
    for token in revoked {
        state.live.disconnect_token(token);
    }
    state.changed(state.server_topics(id));
    Ok(StatusCode::NO_CONTENT)
}
