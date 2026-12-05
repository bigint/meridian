//! Settings' integrations tab: the keys Meridian reaches other services
//! with (the GitHub token and the Cloudflare API token), how each is doing,
//! and the Cloudflare tunnel and every service's domain with its DNS record.
//!
//! - `GET /api/integrations` (listIntegrations)
//! - `PUT /api/integrations/{key}` (setIntegration): the value is checked
//!   with the service it is for before it is kept.
//! - `DELETE /api/integrations/{key}` (deleteIntegration): forgetting the
//!   Cloudflare token first deletes the tunnel and the records Meridian made.

use std::collections::BTreeMap;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use meridian_proto::runtime::report;
use sqlx::PgConnection;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    DnsState, ErrorBody, FormErrors, Integration, IntegrationDomain, IntegrationKeyParams,
    IntegrationList, IntegrationRemoved, IntegrationTunnel, IntegrationValue, Tone, ValueSource,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::cloudflare::rows::{self, TunnelRow};
use crate::cloudflare::{self, CloudflareError};
use crate::events::{self, Event};
use crate::form::FieldErrors;
use crate::github::{self, TokenFrom};
use crate::store;
use crate::vault::{Secret, secrets};

/// The key of the GitHub token.
const GITHUB: &str = "GITHUB_PAT";
/// The key of the Cloudflare API token.
const CLOUDFLARE: &str = "CLOUDFLARE_API_TOKEN";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_integrations))
        .routes(routes!(set_integration, delete_integration))
}

/// The keys Meridian reaches other services with, and how each one is doing
#[utoipa::path(
    get,
    path = "/api/integrations",
    operation_id = "listIntegrations",
    responses(
        (status = 200, description = "The keys, in a fixed order.", body = IntegrationList),
    )
)]
async fn list_integrations(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<IntegrationList>, ApiError> {
    let db = state.store.read();
    let tunnel = rows::tunnel(db).await?;
    let connected = cloudflare::has_token(db)
        .await
        .map_err(ApiError::internal)?;
    let last = state.cloudflare.last();
    let keys = vec![
        github_integration(&state).await?,
        cloudflare_integration(connected, tunnel.as_ref(), last.problems),
    ];
    let target = tunnel
        .as_ref()
        .and_then(|t| t.tunnel_id.as_deref())
        .map(cloudflare::tunnel_target);
    let made: BTreeMap<String, String> = rows::dns_records(db)
        .await?
        .into_iter()
        .map(|r| (r.name, r.content))
        .collect();
    let domains = rows::owned_domains(db)
        .await?
        .into_iter()
        .map(|d| {
            let (dns, dns_error) = if !connected {
                (None, None)
            } else if let Some(problem) = last.domains.get(&d.name) {
                (Some(DnsState::Problem), Some(problem.clone()))
            } else if last.outside.contains(&d.name) {
                (Some(DnsState::Outside), None)
            } else if target.is_some() && made.get(&d.name) == target.as_ref() {
                (Some(DnsState::Ok), None)
            } else {
                (Some(DnsState::Pending), None)
            };
            IntegrationDomain {
                name: d.name,
                service_id: d.service_id,
                service_name: d.service_name,
                project_id: d.project_id,
                project_name: d.project_name,
                target: target.clone(),
                dns,
                dns_error,
            }
        })
        .collect();
    let tunnels = tunnel
        .map(|t| IntegrationTunnel {
            name: t.name,
            id: t.tunnel_id,
            status: t.status,
            connections: usize::try_from(t.connections).unwrap_or_default(),
            error: t.error,
            checked_at: t.checked_at,
        })
        .into_iter()
        .collect();
    Ok(Json(IntegrationList {
        keys,
        can_keep: state.vault.is_some(),
        tunnels,
        domains,
    }))
}

impl From<TokenFrom> for ValueSource {
    fn from(from: TokenFrom) -> Self {
        match from {
            TokenFrom::Settings => Self::Settings,
            TokenFrom::Environment => Self::Environment,
        }
    }
}

/// A secret key with nothing known about it yet.
fn secret_key(key: &str) -> Integration {
    Integration {
        key: key.to_owned(),
        removable: false,
        set: false,
        from: None,
        status: None,
        tone: None,
        problems: Vec::new(),
    }
}

/// The GitHub token: kept in Settings, else `GITHUB_PAT` from the
/// environment; only the one in Settings can be removed here, even when it
/// no longer opens.
async fn github_integration(state: &AppState) -> Result<Integration, ApiError> {
    let from = github::token_from(&state.store, state.vault.as_ref(), &state.config)
        .await
        .map(ValueSource::from);
    let kept = secrets::exists(state.store.read(), Secret::GitHubToken)
        .await
        .map_err(ApiError::internal)?;
    Ok(Integration {
        set: from.is_some(),
        removable: kept,
        from,
        ..secret_key(GITHUB)
    })
}

/// The Cloudflare token, with the tunnel's state and the last pass's
/// problems.
fn cloudflare_integration(
    connected: bool,
    tunnel: Option<&TunnelRow>,
    last_problems: Vec<String>,
) -> Integration {
    let mut it = secret_key(CLOUDFLARE);
    if !connected {
        return it;
    }
    it.set = true;
    it.removable = true;
    it.from = Some(ValueSource::Settings);
    match tunnel {
        Some(t) if t.tunnel_id.is_some() => {
            it.status = Some(tunnel_status(t));
            it.tone = Some(if t.status.as_deref() == Some("healthy") {
                Tone::Ok
            } else {
                Tone::Warn
            });
            it.problems.extend(t.error.clone());
        }
        _ => {
            it.status = Some("Making the tunnel".to_owned());
            it.tone = Some(Tone::Warn);
        }
    }
    it.problems.extend(last_problems);
    if !it.problems.is_empty() {
        it.tone = Some(Tone::Bad);
    }
    it
}

/// The tunnel in a few words: Cloudflare's word for it and how many
/// connections the nodes hold open.
fn tunnel_status(t: &TunnelRow) -> String {
    let status = t.status.as_deref().unwrap_or("not checked yet");
    let plural = if t.connections == 1 { "" } else { "s" };
    format!("Tunnel {status}, {} connection{plural}", t.connections)
}

/// 422 with `message` on the value.
fn value_error(message: impl Into<String>) -> ApiError {
    ApiError::invalid(FieldErrors::one("value", message))
}

/// Check a key's value with the service it is for, then keep it, sealed when it is secret
#[utoipa::path(
    put,
    path = "/api/integrations/{key}",
    operation_id = "setIntegration",
    params(IntegrationKeyParams),
    request_body(content = IntegrationValue, content_type = "application/json"),
    responses(
        (status = 204, description = "Checked and kept."),
        (status = 404, description = "No such key.", body = ErrorBody),
        (status = 422, description = "The value is missing, or the service refused it.", body = FormErrors),
    )
)]
async fn set_integration(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IntegrationKeyParams { key }): Path<IntegrationKeyParams>,
    JsonBody(body): JsonBody<IntegrationValue>,
) -> Result<StatusCode, ApiError> {
    let value = body.value.trim();
    if key != GITHUB && key != CLOUDFLARE {
        return Err(ApiError::not_found("key"));
    }
    if value.is_empty() {
        return Err(value_error("can't be blank"));
    }
    if state.vault.is_none() {
        return Err(value_error("can't be kept without MERIDIAN_SECRETS_KEY"));
    }
    let actor = signed_in.user.id;
    if key == GITHUB {
        let login = github::check_token(&state.http, &state.config.github_api_url, value)
            .await
            .map_err(|err| value_error(err.to_string()))?;
        let mut tx = state.store.write().await?;
        github::save_token(&mut tx, state.vault.as_ref(), value)
            .await
            .map_err(ApiError::internal)?;
        let summary = format!("Saved {GITHUB} for {login}");
        record(&mut tx, actor, "integration.set", summary).await?;
        tx.commit().await?;
        use_github(&state).await;
    } else {
        let account = state
            .cloudflare
            .save_token(value)
            .await
            .map_err(|err| refused(&err))?;
        let summary = format!("Saved {CLOUDFLARE} for {account}");
        record_after(&state, actor, "integration.set", summary).await;
    }
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Saving the Cloudflare token failed: what Cloudflare refused, as a form
/// error reads it, or that it didn't answer.
fn refused(err: &CloudflareError) -> ApiError {
    if let Some(message) = refusal(err) {
        return value_error(message);
    }
    tracing::warn!(error = %report(err), "save the Cloudflare token");
    value_error("Cloudflare didn't answer; try again in a minute")
}

/// What Cloudflare refused, as a form error reads it.
fn refusal(err: &CloudflareError) -> Option<String> {
    let CloudflareError::Api(answer) = err else {
        return None;
    };
    let message = answer.messages.join("; ");
    if matches!(answer.status, 404 | 422) {
        return Some(message);
    }
    if message.is_empty() {
        return Some(format!(
            "Cloudflare refused it: it answered {}",
            answer.status
        ));
    }
    Some(format!("Cloudflare refused it: {message}"))
}

#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's summary, word for word"
)]
/// Forget a key; for CLOUDFLARE_API_TOKEN, first delete the tunnel and records Meridian made
#[utoipa::path(
    delete,
    path = "/api/integrations/{key}",
    operation_id = "deleteIntegration",
    params(IntegrationKeyParams),
    responses(
        (status = 200, description = "Forgotten; left lists what Cloudflare refused to delete.", body = IntegrationRemoved),
        (status = 404, description = "No such key, or it can't be removed.", body = ErrorBody),
    )
)]
async fn delete_integration(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IntegrationKeyParams { key }): Path<IntegrationKeyParams>,
) -> Result<Json<IntegrationRemoved>, ApiError> {
    let actor = signed_in.user.id;
    let summary = format!("Removed {key}");
    let left = match key.as_str() {
        GITHUB => {
            let mut tx = state.store.write().await?;
            github::delete_token(&mut tx)
                .await
                .map_err(ApiError::internal)?;
            record(&mut tx, actor, "integration.removed", summary).await?;
            tx.commit().await?;
            use_github(&state).await;
            Vec::new()
        }
        CLOUDFLARE => {
            let left = state
                .cloudflare
                .disconnect()
                .await
                .map_err(ApiError::internal)?;
            record_after(&state, actor, "integration.removed", summary).await;
            left
        }
        _ => return Err(ApiError::not_found("key")),
    };
    state.changed();
    Ok(Json(IntegrationRemoved { left }))
}

/// Points the process's GitHub client at the token in use now.
async fn use_github(state: &AppState) {
    github::use_github(
        &state.store,
        state.vault.as_ref(),
        &state.git,
        &state.config,
    )
    .await;
}

/// Keeps an event about Meridian's own settings, in the write transaction
/// that makes the change.
async fn record(
    conn: &mut PgConnection,
    actor: Uuid,
    action: &str,
    summary: String,
) -> Result<(), ApiError> {
    events::record(
        conn,
        Event {
            action,
            actor: Some(actor),
            subject: None,
            details: events::summary(summary),
            at: store::now(),
        },
    )
    .await
    .map_err(ApiError::internal)
}

/// [`record`] for a change the Cloudflare reconciler already committed in a
/// transaction of its own. The change stands either way, so a failure here
/// is logged, not answered.
async fn record_after(state: &AppState, actor: Uuid, action: &str, summary: String) {
    let recorded = async {
        let mut tx = state.store.write().await?;
        record(&mut tx, actor, action, summary).await?;
        tx.commit().await?;
        Ok::<_, ApiError>(())
    };
    if let Err(err) = recorded.await {
        tracing::warn!(action, error = ?err, "record an integration event");
    }
}
