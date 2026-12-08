use std::collections::BTreeMap;

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{get, put};
use meridian_proto::runtime::report;

use super::model::{
    Cloudflare, CloudflareDomain, CloudflareRemoved, CloudflareToken, CloudflareTunnel, DnsState,
    Tone,
};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::cloudflare::rows::{self, TunnelRow};
use crate::cloudflare::{self, CloudflareError, Status};
use crate::form::FieldErrors;
use crate::live::Topic;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/cloudflare", get(get_cloudflare))
        .route(
            "/api/cloudflare/token",
            put(set_cloudflare_token).delete(delete_cloudflare_token),
        )
}

/// The token, the tunnels, and every service's domain with its DNS record
async fn get_cloudflare(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Cloudflare>, ApiError> {
    let db = state.store.read();
    let tunnels = rows::tunnels(db).await?;
    let token_set = cloudflare::has_token(db)
        .await
        .map_err(ApiError::internal)?;
    let last = state.cloudflare.last().await?;
    let made: BTreeMap<String, String> = rows::dns_records(db)
        .await?
        .into_iter()
        .map(|r| (r.name, r.content))
        .collect();
    let domains = rows::owned_domains(db)
        .await?
        .into_iter()
        .map(|d| {
            let target = last.targets.get(&d.name).cloned();
            let (dns, dns_error) = dns_state(token_set, &last, target.as_ref(), &made, &d.name);
            CloudflareDomain {
                name: d.name,
                service_id: d.service_id,
                service_name: d.service_name,
                project_id: d.project_id,
                project_name: d.project_name,
                dns,
                dns_error,
                target,
            }
        })
        .collect();
    let (status, tone, problems) = overall(token_set, &tunnels, last.problems);
    Ok(Json(Cloudflare {
        token_set,
        status,
        tone,
        problems,
        tunnels: tunnels
            .into_iter()
            .map(|t| CloudflareTunnel {
                region: t.region,
                name: t.name,
                status: t.status,
                connections: usize::try_from(t.connections).unwrap_or_default(),
                error: t.error,
                checked_at: t.checked_at,
            })
            .collect(),
        domains,
    }))
}

fn dns_state(
    token_set: bool,
    last: &Status,
    target: Option<&String>,
    made: &BTreeMap<String, String>,
    name: &str,
) -> (Option<DnsState>, Option<String>) {
    if !token_set {
        (None, None)
    } else if let Some(problem) = last.domains.get(name) {
        (Some(DnsState::Problem), Some(problem.clone()))
    } else if last.outside.contains(name) {
        (Some(DnsState::Outside), None)
    } else if target.is_some() && made.get(name) == target {
        (Some(DnsState::Ok), None)
    } else {
        (Some(DnsState::Pending), None)
    }
}

fn overall(
    token_set: bool,
    tunnels: &[TunnelRow],
    last_problems: Vec<String>,
) -> (Option<String>, Option<Tone>, Vec<String>) {
    let (mut status, mut tone, mut problems) = (None, None, Vec::new());
    if token_set {
        let made: Vec<&TunnelRow> = tunnels.iter().filter(|t| t.tunnel_id.is_some()).collect();
        if made.is_empty() {
            status = Some("Making the tunnels".to_owned());
            tone = Some(Tone::Warn);
        } else {
            let healthy = made
                .iter()
                .filter(|t| t.status.as_deref() == Some("healthy"))
                .count();
            let connections: i64 = made.iter().map(|t| t.connections).sum();
            let plural = |n: i64, word: &str| {
                if n == 1 {
                    format!("{n} {word}")
                } else {
                    format!("{n} {word}s")
                }
            };
            let count = i64::try_from(made.len()).unwrap_or(i64::MAX);
            status = Some(format!(
                "{} healthy of {}, {}",
                healthy,
                plural(count, "tunnel"),
                plural(connections, "connection")
            ));
            tone = Some(if healthy == made.len() {
                Tone::Ok
            } else {
                Tone::Warn
            });
        }
        problems.extend(
            tunnels
                .iter()
                .filter_map(|t| t.error.as_ref().map(|e| format!("{}: {e}", t.region))),
        );
        problems.extend(last_problems);
        if !problems.is_empty() {
            tone = Some(Tone::Bad);
        }
    }
    (status, tone, problems)
}

fn value_error(message: impl Into<String>) -> ApiError {
    ApiError::invalid(FieldErrors::one("value", message))
}

/// Check the token with Cloudflare, then keep it sealed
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
    state.changed([Topic::Settings]);
    Ok(StatusCode::NO_CONTENT)
}

fn refused(err: &CloudflareError) -> ApiError {
    if let Some(message) = refusal(err) {
        return value_error(message);
    }
    tracing::warn!(error = %report(err), "save the Cloudflare token");
    value_error("Cloudflare didn't answer; try again in a minute")
}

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
async fn delete_cloudflare_token(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<CloudflareRemoved>, ApiError> {
    let left = state
        .cloudflare
        .disconnect()
        .await
        .map_err(ApiError::internal)?;
    state.changed([Topic::Settings]);
    Ok(Json(CloudflareRemoved { left }))
}
