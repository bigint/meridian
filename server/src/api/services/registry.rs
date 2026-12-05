//! An image service's registry credentials: kept, sealed, or forgotten.
//! They are kept for the registry of the image its settings page shows,
//! the staged one when there is one, and sign in only to an image on it.
//! They apply at once: every node pulls with them from its next deploy of
//! the service on. The password is never answered.

use axum::extract::State;
use axum::http::StatusCode;
use meridian_proto::node::RegistryAuth;
use uuid::Uuid;

use super::MSG_NO_VAULT;
use crate::api::model::{ErrorBody, FormErrors, IdParams, RegistryCredentials};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::registry::registry_host;
use crate::service::{self, CredentialsError, KIND_IMAGE};
use crate::store;

/// The longest username or password kept, in bytes.
const MAX_CREDENTIAL: usize = 4 << 10;

/// The credentials as given, checked: 422 by field for a blank or overlong
/// one.
pub(super) fn credentials_in(input: RegistryCredentials) -> Result<RegistryAuth, ApiError> {
    let auth = RegistryAuth {
        username: input.username.trim().to_owned(),
        password: input.password,
    };
    let mut bad = FieldErrors::new();
    for (field, value) in [("username", &auth.username), ("password", &auth.password)] {
        if value.trim().is_empty() {
            bad.add(field, "is required");
        } else if value.len() > MAX_CREDENTIAL {
            bad.add(field, "is at most 4,096 characters");
        }
    }
    bad.into_result()?;
    Ok(auth)
}

/// Credentials that can't be kept: 409 without a vault (no
/// `MERIDIAN_SECRETS_KEY`), else 500.
pub(super) fn credentials_error(err: CredentialsError) -> ApiError {
    match err {
        CredentialsError::NoVault(_) => ApiError::message(StatusCode::CONFLICT, MSG_NO_VAULT),
        err => ApiError::internal(err),
    }
}

/// Keep the credentials the service's image registry takes; they apply at once
#[utoipa::path(
    put,
    path = "/api/services/{id}/registry",
    operation_id = "putServiceRegistry",
    params(IdParams),
    request_body = RegistryCredentials,
    responses(
        (status = 204, description = "Saved, for the registry of the service's image: the staged one when there is one."),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "The service builds from a repository, which takes no registry credentials; or credentials need MERIDIAN_SECRETS_KEY, which isn't set.", body = ErrorBody),
        (status = 422, description = "The form has problems, by field: username or password.", body = FormErrors),
    )
)]
pub(super) async fn put_service_registry(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<RegistryCredentials>,
) -> Result<StatusCode, ApiError> {
    let auth = credentials_in(input)?;
    let vault = state
        .vault
        .as_ref()
        .ok_or_else(|| credentials_error(CredentialsError::NoVault(id)))?;
    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // The image the settings page shows: one staged is the one about to
    // run, and the one the credentials are being given for.
    let source = &svc.draft.as_ref().unwrap_or(&svc.settings).source;
    if source.kind != KIND_IMAGE {
        return Err(ApiError::message(
            StatusCode::CONFLICT,
            "This service builds from a repository: only an image service pulls with registry credentials.",
        ));
    }
    service::set_credentials(&mut *tx, vault, svc.id, &source.image, &auth, now)
        .await
        .map_err(credentials_error)?;
    // The event names the registry and the username, never the password.
    record(
        &mut tx,
        user.id,
        svc.id,
        format!(
            "Set the registry credentials of {} for {} to {:?}",
            svc.name,
            registry_host(&source.image),
            auth.username
        ),
        now,
    )
    .await?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Forget the credentials the service's image registry takes; at once
#[utoipa::path(
    delete,
    path = "/api/services/{id}/registry",
    operation_id = "deleteServiceRegistry",
    params(IdParams),
    responses(
        (status = 204, description = "Forgotten."),
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn delete_service_registry(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    if service::clear_credentials(&mut *tx, svc.id).await? {
        let summary = format!("Removed the registry credentials of {}", svc.name);
        record(&mut tx, user.id, svc.id, summary, now).await?;
        tx.commit().await?;
        state.changed();
    }
    Ok(StatusCode::NO_CONTENT)
}

async fn record(
    tx: &mut store::Tx,
    actor: Uuid,
    service: Uuid,
    summary: String,
    now: time::OffsetDateTime,
) -> Result<(), ApiError> {
    events::record(
        &mut **tx,
        Event {
            action: "service.registry",
            actor: Some(actor),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: service,
            }),
            details: events::summary(summary),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)
}
