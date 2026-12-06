//! Settings · Cloudflare: the API token, how the tunnel is doing, and every
//! service's domain with its DNS record. A token is checked with Cloudflare
//! before it is kept; deleting it first deletes the tunnel and the records
//! Meridian made.

use std::collections::BTreeMap;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use meridian_proto::runtime::report;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    Cloudflare, CloudflareDomain, CloudflareRemoved, CloudflareToken, CloudflareTunnel, DnsState,
    Tone,
};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::cloudflare::rows::{self, TunnelRow};
use crate::cloudflare::{self, CloudflareError};
use crate::form::FieldErrors;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_cloudflare))
        .routes(routes!(set_cloudflare_token, delete_cloudflare_token))
}

/// The token, the tunnel, and every service's domain with its DNS record
#[utoipa::path(
    get,
    path = "/api/cloudflare",
    operation_id = "getCloudflare",
    responses(
        (status = 200, description = "The token, the tunnel and the domains.", body = Cloudflare),
    )
)]
async fn get_cloudflare(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Cloudflare>, ApiError> {
    let db = state.store.read();
    let tunnel = rows::tunnel(db).await?;
    let token_set = cloudflare::has_token(db)
        .await
        .map_err(ApiError::internal)?;
    let last = state.cloudflare.last();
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
            let (dns, dns_error) = if !token_set {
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
            CloudflareDomain {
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
    let (mut status, mut tone, mut problems) = (None, None, Vec::new());
    if token_set {
        match &tunnel {
            Some(t) if t.tunnel_id.is_some() => {
                status = Some(tunnel_status(t));
                tone = Some(if t.status.as_deref() == Some("healthy") {
                    Tone::Ok
                } else {
                    Tone::Warn
                });
                problems.extend(t.error.clone());
            }
            _ => {
                status = Some("Making the tunnel".to_owned());
                tone = Some(Tone::Warn);
            }
        }
        problems.extend(last.problems);
        if !problems.is_empty() {
            tone = Some(Tone::Bad);
        }
    }
    Ok(Json(Cloudflare {
        token_set,
        status,
        tone,
        problems,
        tunnel: tunnel.map(|t| CloudflareTunnel {
            name: t.name,
            status: t.status,
            connections: usize::try_from(t.connections).unwrap_or_default(),
            error: t.error,
            checked_at: t.checked_at,
        }),
        domains,
    }))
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

/// Check the token with Cloudflare, then keep it sealed
#[utoipa::path(
    put,
    path = "/api/cloudflare/token",
    operation_id = "setCloudflareToken",
    request_body(content = CloudflareToken, content_type = "application/json"),
    responses(
        (status = 204, description = "Checked and kept."),
    )
)]
async fn set_cloudflare_token(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(body): JsonBody<CloudflareToken>,
) -> Result<StatusCode, ApiError> {
    let value = body.value.trim();
    if value.is_empty() {
        return Err(value_error("can't be blank"));
    }
    state
        .cloudflare
        .save_token(value)
        .await
        .map_err(|err| refused(&err))?;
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

/// Forget the token, after deleting the tunnel and records Meridian made
#[utoipa::path(
    delete,
    path = "/api/cloudflare/token",
    operation_id = "deleteCloudflareToken",
    responses(
        (status = 200, description = "Forgotten; left lists what Cloudflare refused to delete.", body = CloudflareRemoved),
    )
)]
async fn delete_cloudflare_token(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<CloudflareRemoved>, ApiError> {
    let left = state
        .cloudflare
        .disconnect()
        .await
        .map_err(ApiError::internal)?;
    state.changed();
    Ok(Json(CloudflareRemoved { left }))
}
