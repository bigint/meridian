//! Owned by server-fleet: agent tokens.
//!
//! - `GET /api/agent-tokens` (listAgentTokens)
//! - `POST /api/agent-tokens` (createAgentToken): `agents::create`.
//! - `DELETE /api/agent-tokens/{id}` (revokeAgentToken): `agents::revoke`,
//!   then `Hub::disconnect_token`.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use time::OffsetDateTime;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::jointokens::release;
use super::model::{
    AgentTokenCreated, AgentTokenInfo, AgentTokenInput, AgentTokenList, ErrorBody, FormErrors,
    IdParams, NamedRef,
};
use super::servers::Fleet;
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::agents::{self, AgentTokenError};
use crate::config::Config;
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::store;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_agent_tokens, create_agent_token))
        .routes(routes!(revoke_agent_token))
}

/// Agent tokens, and the servers whose agents are silent or never reported
#[utoipa::path(
    get,
    path = "/api/agent-tokens",
    operation_id = "listAgentTokens",
    responses(
        (status = 200, description = "The tokens.", body = AgentTokenList),
    )
)]
async fn list_agent_tokens(
    State(state): State<AppState>,
) -> Result<Json<AgentTokenList>, ApiError> {
    let mut db = state.store.read().begin().await?;
    // Live tokens first, newest first; then revoked ones, most recently
    // revoked first.
    let tokens = sqlx::query_as::<_, TokenRow>(
        "SELECT t.id, t.label, t.fleet, t.server_id, s.name AS server_name,
             t.last_used_at, t.revoked_at, t.created_at
           FROM agent_tokens t LEFT JOIN servers s ON s.id = t.server_id
           ORDER BY t.revoked_at IS NOT NULL, t.revoked_at DESC, t.created_at DESC, t.id DESC",
    )
    .fetch_all(&mut *db)
    .await?
    .into_iter()
    .map(|t| AgentTokenInfo {
        id: t.id,
        label: t.label,
        fleet: t.fleet,
        server: t.server_id.map(|id| NamedRef {
            id,
            name: t.server_name.unwrap_or_default(),
        }),
        last_used_at: t.last_used_at,
        revoked_at: t.revoked_at,
        created_at: t.created_at,
    })
    .collect();
    let fleet = Fleet::load(&mut db, store::now()).await?;
    drop(db);

    let (never, silent) = fleet
        .hosts()
        .filter(|h| !h.reporting || h.stale)
        .partition::<Vec<_>, _>(|h| !h.reporting);
    Ok(Json(AgentTokenList {
        install: install_line(&state.config),
        tokens,
        silent: silent.into_iter().map(|h| fleet.summary(h)).collect(),
        never: never.into_iter().map(|h| fleet.summary(h)).collect(),
    }))
}

/// A token as the list reads it, with its server's name.
#[derive(sqlx::FromRow)]
struct TokenRow {
    id: i64,
    label: String,
    fleet: bool,
    server_id: Option<i64>,
    server_name: Option<String>,
    last_used_at: Option<OffsetDateTime>,
    revoked_at: Option<OffsetDateTime>,
    created_at: OffsetDateTime,
}

/// The command that runs an agent by hand with a token: `meridian-node
/// agent`, which only reports what runs, from this release's image (the
/// latest in development), from where Meridian's own came from, and with
/// Meridian's certificate pin when it has one. Servers join from Servers,
/// Add server; a token here is for an agent run another way. It reads the
/// host through /host, mounted as `install.sh` mounts it. Docker's socket
/// has no read-only mode: whoever holds it has the whole Docker API, so it
/// is mounted as it is.
fn install_line(config: &Config) -> String {
    let image = release(config).unwrap_or("latest");
    let url = config.url.as_str().trim_end_matches('/');
    let pin = if config.pin.is_empty() {
        String::new()
    } else {
        format!(" -e MERIDIAN_PIN={}", config.pin)
    };
    format!(
        r"docker run -d --name meridian-agent --restart unless-stopped \
  -e MERIDIAN_URL={url} -e MERIDIAN_TOKEN=<token>{pin} \
  -v /var/run/docker.sock:/var/run/docker.sock -v /proc:/host/proc:ro \
  -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
  {images}/meridian-node:{image} agent",
        images = config.images,
    )
}

/// Create a token; it is shown once
#[utoipa::path(
    post,
    path = "/api/agent-tokens",
    operation_id = "createAgentToken",
    request_body = AgentTokenInput,
    responses(
        (status = 201, description = "Created.", body = AgentTokenCreated),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn create_agent_token(
    State(state): State<AppState>,
    signed_in: SignedIn,
    JsonBody(body): JsonBody<AgentTokenInput>,
) -> Result<(StatusCode, Json<AgentTokenCreated>), ApiError> {
    let mut errors = FieldErrors::new();
    if body.label.value().is_none() {
        errors.add("label", "is required");
    }
    if body.fleet.value().is_none() {
        errors.add("fleet", "is required");
    }
    errors.into_result()?;
    let label = body.label.value().map_or("", |l| l.trim());
    if label.is_empty() {
        return Err(FieldErrors::one("label", "can't be blank").into());
    }
    let fleet = body.fleet.value().copied().unwrap_or_default();

    let now = store::now();
    let mut tx = state.store.write().await?;
    let (row, token) = agents::create(&mut *tx, label, fleet, now)
        .await
        .map_err(ApiError::internal)?;
    events::record(
        &mut *tx,
        Event {
            action: "agent_token.created",
            actor: Some(signed_in.user.id),
            subject: Some(Subject {
                kind: SubjectType::AgentToken,
                id: row.id,
            }),
            details: events::summary(format!("Created agent token “{label}”")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    Ok((
        StatusCode::CREATED,
        Json(AgentTokenCreated { id: row.id, token }),
    ))
}

/// Revoke a token; agents using it are refused from now on
#[utoipa::path(
    delete,
    path = "/api/agent-tokens/{id}",
    operation_id = "revokeAgentToken",
    params(IdParams),
    responses(
        (status = 204, description = "Revoked."),
        (status = 404, description = "No such token.", body = ErrorBody),
    )
)]
async fn revoke_agent_token(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let (row, revoked) = match agents::revoke(&mut tx, id, now).await {
        Ok(done) => done,
        Err(AgentTokenError::NotFound) => return Err(ApiError::not_found("token")),
        Err(e) => return Err(ApiError::internal(e)),
    };
    // Revoking one already revoked changes nothing, so records nothing.
    if revoked {
        events::record(
            &mut *tx,
            Event {
                action: "agent_token.revoked",
                actor: Some(signed_in.user.id),
                subject: Some(Subject {
                    kind: SubjectType::AgentToken,
                    id: row.id,
                }),
                details: events::summary(format!("Revoked agent token “{}”", row.label)),
                at: now,
            },
        )
        .await
        .map_err(ApiError::internal)?;
    }
    tx.commit().await?;
    // Its open lines close at once, rather than at the next recheck.
    state.live.disconnect_token(id);
    Ok(StatusCode::NO_CONTENT)
}
