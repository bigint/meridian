//! A service's public domains.
//!
//! - `POST /api/services/{id}/domains` (addServiceDomain): with Cloudflare
//!   connected, the domain must be in a zone its token sees.
//! - `DELETE /api/services/{id}/domains/{name}` (removeServiceDomain)

use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{DomainInput, ErrorBody, FormErrors, IdParams, RemoveServiceDomainParams};
use super::services::MSG_NO_SERVICE;
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::cloudflare::{self, CloudflareError};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::report::report;
use crate::{service, store};

/// The longest name DNS allows, and the longest label in one.
const MAX_NAME: usize = 253;
const MAX_LABEL: usize = 63;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(add_service_domain))
        .routes(routes!(remove_service_domain))
}

/// `raw` as a domain is kept: lower case, without a scheme, a trailing slash
/// or a trailing dot. `None` when it isn't a domain name.
fn normal_domain(raw: &str) -> Option<String> {
    let lower = raw.trim().to_lowercase();
    let bare = lower.strip_prefix("https://").unwrap_or(&lower);
    let bare = bare.strip_prefix("http://").unwrap_or(bare);
    let bare = bare.strip_suffix('/').unwrap_or(bare);
    let name = bare.strip_suffix('.').unwrap_or(bare);
    let label_ok = |label: &str| {
        !label.is_empty()
            && label.len() <= MAX_LABEL
            && !label.starts_with('-')
            && !label.ends_with('-')
            && label
                .bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    };
    (name.len() <= MAX_NAME && name.contains('.') && name.split('.').all(label_ok))
        .then(|| name.to_owned())
}

fn refused(message: &str) -> ApiError {
    FieldErrors::one("name", message).into()
}

/// Serve the service on a domain, in a zone the Cloudflare token can see
#[utoipa::path(
    post,
    path = "/api/services/{id}/domains",
    operation_id = "addServiceDomain",
    params(IdParams),
    request_body = DomainInput,
    responses(
        (status = 204, description = "Added; its record follows within a minute."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 422, description = "The domain isn't one, is taken, or isn't in a zone the token can see.", body = FormErrors),
    )
)]
async fn add_service_domain(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<DomainInput>,
) -> Result<StatusCode, ApiError> {
    if input.name.trim().is_empty() {
        return Err(refused("can't be blank"));
    }
    let name = normal_domain(&input.name)
        .ok_or_else(|| refused("isn't a domain name, such as shop.example.com"))?;
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE))?;
    let taken = sqlx::query_scalar!(
        r#"SELECT EXISTS (SELECT 1 FROM service_domains WHERE name = ?) AS "taken!: bool""#,
        name
    )
    .fetch_one(state.store.read())
    .await?;
    if taken {
        return Err(refused("is already a service's domain"));
    }
    if let Some(problem) = zone_problem(&state, &name)
        .await
        .map_err(ApiError::internal)?
    {
        return Err(refused(problem));
    }

    let now = store::now();
    let at = now.unix_timestamp();
    let mut tx = state.store.write().await?;
    // The checks above ran outside this transaction: another add of the
    // name, or the service's deletion, may have landed since.
    let inserted = sqlx::query!(
        "INSERT INTO service_domains (service_id, name, created_at) VALUES (?, ?, ?)",
        svc.id,
        name,
        at
    )
    .execute(&mut *tx)
    .await;
    if let Err(err) = inserted {
        return Err(match err.as_database_error() {
            Some(db) if db.is_unique_violation() => refused("is already a service's domain"),
            Some(db) if db.is_foreign_key_violation() => {
                ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE)
            }
            _ => err.into(),
        });
    }
    events::record(
        &mut *tx,
        Event {
            action: "service.domain_added",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details: events::summary(format!("Added {name} to {}", svc.name)),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Why Cloudflare can't serve `name`: `None` when it can, or isn't
/// connected yet, so domains can be added before the token is.
async fn zone_problem(
    state: &AppState,
    name: &str,
) -> Result<Option<&'static str>, CloudflareError> {
    let Some(token) = cloudflare::token(&state.store, state.vault.as_ref()).await? else {
        return Ok(None);
    };
    let zones = match state.cloudflare.client(&token).list_zones().await {
        Ok(zones) => zones,
        Err(err) => {
            tracing::warn!(error = report(&err), "list Cloudflare zones");
            return Ok(Some("Cloudflare didn't answer; try again in a minute"));
        }
    };
    Ok(cloudflare::zone_for(&zones, name).is_none().then_some(
        "isn't in a zone the Cloudflare token can see: add its domain to the Cloudflare account first",
    ))
}

/// Stop serving the service on one of its own domains
#[utoipa::path(
    delete,
    path = "/api/services/{id}/domains/{name}",
    operation_id = "removeServiceDomain",
    params(RemoveServiceDomainParams),
    responses(
        (status = 204, description = "Removed; its record goes within a minute."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
    )
)]
async fn remove_service_domain(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(RemoveServiceDomainParams { id, name }): Path<RemoveServiceDomainParams>,
) -> Result<StatusCode, ApiError> {
    let not_found = || {
        ApiError::message(
            StatusCode::NOT_FOUND,
            "That domain isn't one of the service's.",
        )
    };
    // A name that isn't a domain matches no row, as Go's blank one did.
    let name = normal_domain(&name).unwrap_or_default();
    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id).await?.ok_or_else(not_found)?;
    let removed = sqlx::query!(
        "DELETE FROM service_domains WHERE service_id = ? AND name = ?",
        svc.id,
        name
    )
    .execute(&mut *tx)
    .await?
    .rows_affected();
    if removed == 0 {
        return Err(not_found());
    }
    events::record(
        &mut *tx,
        Event {
            action: "service.domain_removed",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details: events::summary(format!("Removed {name} from {}", svc.name)),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
