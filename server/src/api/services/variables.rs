//! A service's variables: read with their values, and replaced.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use serde_json::json;

use super::{MSG_NO_SERVICE, MSG_NO_VAULT};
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
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
    )
)]
pub(super) async fn get_service_variables(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<Variables>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    if service::get(&mut *conn, id).await?.is_none() {
        return Err(ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE));
    }
    match deployments::variables(&mut conn, state.vault.as_ref(), id).await {
        Ok(vars) => Ok(Json(Variables {
            vars: StringMap(vars),
        })),
        Err(DeployError::NoVault) => Err(ApiError::message(StatusCode::CONFLICT, MSG_NO_VAULT)),
        Err(err) => Err(ApiError::internal(err)),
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
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
pub(super) async fn put_service_variables(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<Variables>,
) -> Result<StatusCode, ApiError> {
    let vars = input.vars.0;
    let mut bad: Vec<String> = vars
        .keys()
        .filter(|name| !valid_variable_name(name))
        .map(|name| {
            format!(
                "{name} isn't a variable name: use letters, digits and _, not starting with a digit"
            )
        })
        .collect();
    if !vars.is_empty() && state.vault.is_none() {
        bad.push("Variables need MERIDIAN_SECRETS_KEY".to_owned());
    }
    if !bad.is_empty() {
        bad.sort();
        let mut invalid = FieldErrors::new();
        for problem in bad {
            invalid.add("vars", problem);
        }
        return Err(invalid.into());
    }

    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE))?;
    let vault = state.vault.as_ref();
    let old = deployments::variables(&mut tx, vault, svc.id)
        .await
        .map_err(ApiError::internal)?;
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
        .map_err(ApiError::internal)?;
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE services SET variables_changed_at = ?, updated_at = ? WHERE id = ?",
        at,
        at,
        svc.id
    )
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
