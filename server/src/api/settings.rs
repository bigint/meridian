//! Settings: where the hub is (Hub location), and the signed-in user's
//! account (Account). The `account` table holds the hub's location.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;
use uuid::Uuid;

use super::model::{
    ErrorBody, Field, FormErrors, HubLocation, HubLocationRequest, Settings, UserSettingsRequest,
};
use super::servers::check_coordinates;
use super::session::{auth_failure, user_json};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::auth::UserUpdate;
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::store;

/// The hub's location is the one row of `account`.
const ACCOUNT_ID: i64 = 1;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_settings))
        .routes(routes!(update_hub_location))
        .routes(routes!(update_user_settings))
}

/// The hub's location and the signed-in user
#[utoipa::path(
    get,
    path = "/api/settings",
    operation_id = "getSettings",
    responses(
        (status = 200, description = "The settings.", body = Settings),
    )
)]
async fn get_settings(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
) -> Result<Json<Settings>, ApiError> {
    let location = sqlx::query_as::<_, HubLocation>(
        "SELECT location_name, latitude, longitude FROM account WHERE id = $1",
    )
    .bind(ACCOUNT_ID)
    .fetch_one(state.store.read())
    .await?;
    Ok(Json(Settings {
        location,
        user: user_json(&user),
    }))
}

/// Save the hub's location
#[utoipa::path(
    put,
    path = "/api/settings/location",
    operation_id = "updateHubLocation",
    request_body = HubLocationRequest,
    responses(
        (status = 204, description = "Saved."),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn update_hub_location(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    JsonBody(form): JsonBody<HubLocationRequest>,
) -> Result<StatusCode, ApiError> {
    // Every key must be sent; null is how a value is cleared.
    let mut invalid = FieldErrors::new();
    for (name, sent) in [
        ("location_name", form.location_name.is_sent()),
        ("latitude", form.latitude.is_sent()),
        ("longitude", form.longitude.is_sent()),
    ] {
        if !sent {
            invalid.add(name, "is required");
        }
    }
    if !invalid.is_empty() {
        return Err(ApiError::invalid(invalid));
    }
    let latitude = form.latitude.into_value();
    let longitude = form.longitude.into_value();
    check_coordinates(&mut invalid, latitude, longitude);
    invalid.into_result()?;

    // A blank name clears it, as a null does.
    let location_name = match form.location_name {
        Field::Value(name) => Some(name.trim().to_owned()).filter(|n| !n.is_empty()),
        Field::Missing | Field::Null => None,
    };
    let now = store::now();
    let mut tx = state.store.write().await?;
    sqlx::query(
        "UPDATE account SET location_name = $1, latitude = $2, longitude = $3, updated_at = $4
         WHERE id = $5",
    )
    .bind(location_name)
    .bind(latitude)
    .bind(longitude)
    .bind(now)
    .bind(ACCOUNT_ID)
    .execute(&mut *tx)
    .await?;
    events::record(
        &mut *tx,
        Event {
            action: "settings.updated",
            actor: Some(user.id),
            // The account is the one row of its table: its events name it
            // by the nil id.
            subject: Some(Subject {
                kind: SubjectType::Account,
                id: Uuid::nil(),
            }),
            details: events::summary("Updated the hub's location"),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    Ok(StatusCode::NO_CONTENT)
}

/// Save the signed-in user's name, email address and password
#[utoipa::path(
    put,
    path = "/api/settings/user",
    operation_id = "updateUserSettings",
    request_body = UserSettingsRequest,
    responses(
        (status = 204, description = "Saved. A new password signs out every other session."),
        (status = 422, description = "The form has problems, current_password among them when it is missing or wrong.", body = FormErrors),
        (status = 429, description = "Too many password attempts.", body = ErrorBody,
            headers(("Retry-After" = String))),
    )
)]
async fn update_user_settings(
    State(state): State<AppState>,
    SignedIn { user, session }: SignedIn,
    JsonBody(form): JsonBody<UserSettingsRequest>,
) -> Result<StatusCode, ApiError> {
    // Every key must carry a value; a blank password keeps the current one.
    let mut invalid = FieldErrors::new();
    for (name, field) in [
        ("name", &form.name),
        ("email_address", &form.email_address),
        ("password", &form.password),
    ] {
        if field.value().is_none() {
            invalid.add(name, "is required");
        }
    }
    invalid.into_result()?;
    // A password typed here is a guess at the account's, limited per
    // session: only someone signed in can make one, so nobody else's
    // attempts, at signing in or here, can refuse it.
    if !form.current_password.is_empty()
        && let Err(retry_after) = state.auth.current_password_attempt(session.id)
    {
        return Err(ApiError::too_many("Try again later.", retry_after));
    }
    let password = form.password.into_value().unwrap_or_default();
    let new_password = !password.trim().is_empty();
    state
        .auth
        .update_user(
            user.id,
            session.id,
            UserUpdate {
                name: form.name.into_value().unwrap_or_default(),
                email_address: form.email_address.into_value().unwrap_or_default(),
                password,
                current_password: form.current_password,
            },
        )
        .await
        .map_err(auth_failure)?;
    // A new password signed every other session out: their streams close
    // too.
    if new_password {
        state.live.end_other_sessions(user.id, session.id);
    }
    Ok(StatusCode::NO_CONTENT)
}
