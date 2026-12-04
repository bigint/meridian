//! A service's variables: read with their values, and replaced.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use serde_json::json;

use super::MSG_NO_VAULT;
use crate::api::model::{ErrorBody, FormErrors, IdParams, StringMap, Variables};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, DeployError};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::service::{self, valid_variable_name};
use crate::store;

/// The service's variables, with their values
#[utoipa::path(
    get,
    path = "/api/services/{id}/variables",
    operation_id = "getServiceVariables",
    params(IdParams),
    responses(
        (status = 200, description = "The variables.", body = Variables),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "Variables need MERIDIAN_SECRETS_KEY, which isn't set.", body = ErrorBody),
    )
)]
pub(super) async fn get_service_variables(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<Variables>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    if service::get(&mut *conn, id).await?.is_none() {
        return Err(ApiError::not_found("service"));
    }
    let vars = deployments::variables(&mut conn, state.vault.as_ref(), id)
        .await
        .map_err(variables_error)?;
    Ok(Json(Variables {
        vars: StringMap(vars),
    }))
}

/// Variables that can't be read or kept: 409 without a vault (no
/// `MERIDIAN_SECRETS_KEY`), else 500.
fn variables_error(err: DeployError) -> ApiError {
    match err {
        DeployError::NoVault => ApiError::message(StatusCode::CONFLICT, MSG_NO_VAULT),
        err => ApiError::internal(err),
    }
}

/// Replace the service's variables; they deploy with the next apply
#[utoipa::path(
    put,
    path = "/api/services/{id}/variables",
    operation_id = "putServiceVariables",
    params(IdParams),
    request_body = Variables,
    responses(
        (status = 204, description = "Saved."),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "Variables need MERIDIAN_SECRETS_KEY, which isn't set.", body = ErrorBody),
        (status = 422, description = "Names that aren't variable names, each under vars.<name>.", body = FormErrors),
    )
)]
pub(super) async fn put_service_variables(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<Variables>,
) -> Result<StatusCode, ApiError> {
    let vars = input.vars.0;
    if state.vault.is_none() {
        return Err(variables_error(DeployError::NoVault));
    }
    let mut invalid = FieldErrors::new();
    for name in vars.keys().filter(|name| !valid_variable_name(name)) {
        invalid.add(
            &format!("vars.{name}"),
            "isn't a variable name: use letters, digits and _, not starting with a digit",
        );
    }
    invalid.into_result()?;

    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let vault = state.vault.as_ref();
    let old = deployments::variables(&mut tx, vault, svc.id)
        .await
        .map_err(variables_error)?;
    let mut changed: Vec<&String> = vars
        .iter()
        .filter(|(name, value)| old.get(*name) != Some(value))
        .map(|(name, _)| name)
        .chain(old.keys().filter(|name| !vars.contains_key(*name)))
        .collect();
    if changed.is_empty() {
        return Ok(StatusCode::NO_CONTENT);
    }
    changed.sort();
    deployments::set_variables(&mut tx, vault, svc.id, &vars, now)
        .await
        .map_err(variables_error)?;
    sqlx::query("UPDATE services SET variables_changed_at = $1, updated_at = $2 WHERE id = $3")
        .bind(now)
        .bind(now)
        .bind(svc.id)
        .execute(&mut *tx)
        .await?;
    // The event names the variables, never their values.
    let names: Vec<&str> = changed.iter().map(|n| n.as_str()).collect();
    let mut details = events::summary(format!("Changed {} of {}", names.join(", "), svc.name));
    details.insert("names".to_owned(), json!(names));
    events::record(
        &mut *tx,
        Event {
            action: "variables.changed",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details,
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
