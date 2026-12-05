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
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::config::{self, Config, REPOSITORY};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::join::{self, JoinError};
use crate::servers::{self, Role};
use crate::store;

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
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn create_join_token(
    State(state): State<AppState>,
    signed_in: SignedIn,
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
    let mut tx = state.store.write().await?;
    let token = join::create_token(&mut tx, &roles, now)
        .await
        .map_err(ApiError::internal)?;
    events::record(
        &mut *tx,
        Event {
            action: "join_token.created",
            actor: Some(signed_in.user.id),
            subject: None,
            details: events::summary(format!("Made a join line for a {}", words.join(" and "))),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    Ok((
        StatusCode::CREATED,
        Json(JoinTokenCreated {
            command: join_line(&state.config, &words, &token),
            expires_at: now + join::TOKEN_TTL,
        }),
    ))
}

/// This release's tag, such as `v0.2.0`; `None` in development, where
/// installs take main's `install.sh` and the latest images.
pub(super) fn release(config: &Config) -> Option<&str> {
    Some(config.version.as_str()).filter(|v| !matches!(*v, "" | "dev"))
}

/// The copy-paste command that installs and joins a server: this release's
/// `install.sh`, the copy attached to it, which installs its images by
/// digest (main's, and the latest images, in development), from the
/// repository Meridian was built from and the registry its images came
/// from, and Meridian's certificate pin when it has one. The token goes in
/// the environment, which only root can read, not in `sh`'s world-readable
/// arguments.
fn join_line(config: &Config, roles: &[&str], token: &str) -> String {
    let release = release(config);
    let url = config.url.as_str().trim_end_matches('/');
    let script = match release {
        Some(release) => {
            format!("https://github.com/{REPOSITORY}/releases/download/{release}/install.sh")
        }
        None => format!("https://raw.githubusercontent.com/{REPOSITORY}/main/install.sh"),
    };
    let images = if config.images == config::default_images() {
        String::new()
    } else {
        format!(" MERIDIAN_IMAGES={}", config.images)
    };
    let mut line = format!(
        "curl -fsSL {script} | MERIDIAN_JOIN_TOKEN={token}{images} sh -s -- --role {} --join {url}",
        roles.join(","),
    );
    if let Some(release) = release {
        line.push_str(" --version ");
        line.push_str(release);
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
        (status = 404, description = "No such server.", body = ErrorBody),
    )
)]
async fn delete_server(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let name = servers::get(&mut *tx, id)
        .await?
        .map_or_default(|server| server.name);
    let revoked = match join::delete(&mut tx, id, now).await {
        Ok(revoked) => revoked,
        Err(JoinError::NotFound) => {
            return Err(ApiError::not_found("server"));
        }
        Err(e) => return Err(ApiError::internal(e)),
    };
    events::record(
        &mut *tx,
        Event {
            action: "server.removed",
            actor: Some(signed_in.user.id),
            subject: Some(Subject {
                kind: SubjectType::Server,
                id,
            }),
            details: events::summary(format!("Removed server {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    // The agent lines that authenticated with the tokens the delete just
    // revoked hang up now, not at their next recheck.
    for token in revoked {
        state.live.disconnect_token(token);
    }
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
