//! A domain outside the token's zones is served with no record, for someone else to send to the tunnel.

use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{delete, post};

use super::model::{DomainInput, IdParams, RemoveServiceDomainParams};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::live::Topic;
use crate::store;

const MAX_NAME: usize = 253;
const MAX_LABEL: usize = 63;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/services/{id}/domains", post(add_service_domain))
        .route(
            "/api/services/{id}/domains/{name}",
            delete(remove_service_domain),
        )
}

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

/// Serve the service on a domain
async fn add_service_domain(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<DomainInput>,
) -> Result<StatusCode, ApiError> {
    if input.name.trim().is_empty() {
        return Err(refused("can't be blank"));
    }
    let name = normal_domain(&input.name)
        .ok_or_else(|| refused("isn't a domain name, such as shop.example.com"))?;
    // A service on Meridian's own name would sit on its origin, beside the session cookie.
    if state
        .config
        .url
        .host_str()
        .is_some_and(|host| host.eq_ignore_ascii_case(&name))
    {
        return Err(refused("is Meridian's own address"));
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let inserted = sqlx::query(
        "INSERT INTO service_domains (service_id, name, created_at) VALUES ($1, $2, $3)",
    )
    .bind(id)
    .bind(&name)
    .bind(now)
    .execute(&mut *tx)
    .await;
    if let Err(err) = inserted {
        return Err(match err.as_database_error() {
            Some(db) if db.is_unique_violation() => refused("is already a service's domain"),
            Some(db) if db.is_foreign_key_violation() => ApiError::not_found("service"),
            _ => err.into(),
        });
    }
    tx.commit().await?;
    state.changed(
        state
            .service_topics(id)
            .into_iter()
            .chain([Topic::Settings]),
    );
    Ok(StatusCode::NO_CONTENT)
}

/// Stop serving the service on one of its own domains
async fn remove_service_domain(
    State(state): State<AppState>,
    _: SignedIn,
    Path(RemoveServiceDomainParams { id, name }): Path<RemoveServiceDomainParams>,
) -> Result<StatusCode, ApiError> {
    // A name that isn't a domain matches no row.
    let name = normal_domain(&name).unwrap_or_default();
    let mut tx = state.store.write().await?;
    let removed = sqlx::query("DELETE FROM service_domains WHERE service_id = $1 AND name = $2")
        .bind(id)
        .bind(&name)
        .execute(&mut *tx)
        .await?
        .rows_affected();
    if removed == 0 {
        return Err(ApiError::not_found("domain"));
    }
    tx.commit().await?;
    state.changed(
        state
            .service_topics(id)
            .into_iter()
            .chain([Topic::Settings]),
    );
    Ok(StatusCode::NO_CONTENT)
}
