//! The `account` table holds the hub's location.

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{get, put};

use super::model::{HubLocation, HubLocationRequest, Settings, UserSettingsRequest};
use super::servers::check_coordinates;
use super::session::auth_failure;
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::form::FieldErrors;
use crate::store;

const ACCOUNT_ID: i64 = 1;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/settings", get(get_settings))
        .route("/api/settings/location", put(update_hub_location))
        .route("/api/settings/user", put(update_user_settings))
}

/// The hub's location
async fn get_settings(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Settings>, ApiError> {
    let location = sqlx::query_as::<_, HubLocation>(
        "SELECT location_name, latitude, longitude FROM account WHERE id = $1",
    )
    .bind(ACCOUNT_ID)
    .fetch_one(state.store.read())
    .await?;
    Ok(Json(Settings { location }))
}

/// Save the hub's location
async fn update_hub_location(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(form): JsonBody<HubLocationRequest>,
) -> Result<StatusCode, ApiError> {
    let mut invalid = FieldErrors::new();
    check_coordinates(&mut invalid, form.latitude, form.longitude);
    invalid.into_result()?;

    // A blank name clears it, as a null does.
    let location_name = form
        .location_name
        .map(|name| name.trim().to_owned())
        .filter(|name| !name.is_empty());
    let now = store::now();
    let mut tx = state.store.write().await?;
    sqlx::query(
        "UPDATE account SET location_name = $1, latitude = $2, longitude = $3, updated_at = $4
         WHERE id = $5",
    )
    .bind(location_name)
    .bind(form.latitude)
    .bind(form.longitude)
    .bind(now)
    .bind(ACCOUNT_ID)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(StatusCode::NO_CONTENT)
}

/// Save the signed-in user's name, email address and password
async fn update_user_settings(
    State(state): State<AppState>,
    SignedIn { user, session }: SignedIn,
    JsonBody(form): JsonBody<UserSettingsRequest>,
) -> Result<StatusCode, ApiError> {
    let new_password = !form.password.trim().is_empty();
    state
        .auth
        .update_user(user.id, session.id, form)
        .await
        .map_err(auth_failure)?;
    // A new password signed every other session out: their streams close too.
    if new_password {
        state.live.end_other_sessions(session.id);
    }
    Ok(StatusCode::NO_CONTENT)
}
