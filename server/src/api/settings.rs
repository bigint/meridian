//! Settings' account and user tabs: where the install is, and who signs in.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    AccountSettings, AccountSettingsRequest, Field, FormErrors, Settings, UserSettingsRequest,
};
use super::session::{auth_failure, user_json};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::auth::UserUpdate;
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::store;

/// The account is the one row of `account`.
const ACCOUNT_ID: i64 = 1;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_settings))
        .routes(routes!(update_account_settings))
        .routes(routes!(update_user_settings))
}

/// The install's place, the signed-in user and what Meridian is connected to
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
    let account = sqlx::query_as!(
        AccountSettings,
        "SELECT location_name, latitude, longitude FROM account WHERE id = ?",
        ACCOUNT_ID
    )
    .fetch_one(state.store.read())
    .await?;
    Ok(Json(Settings {
        account,
        user: user_json(&user),
    }))
}

/// Save the install's location
#[utoipa::path(
    put,
    path = "/api/settings/account",
    operation_id = "updateAccountSettings",
    request_body = AccountSettingsRequest,
    responses(
        (status = 204, description = "Saved."),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn update_account_settings(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    JsonBody(form): JsonBody<AccountSettingsRequest>,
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
    if latitude.is_some_and(|l| !(-90.0..=90.0).contains(&l)) {
        invalid.add("latitude", "must be in -90..90");
    }
    if longitude.is_some_and(|l| !(-180.0..=180.0).contains(&l)) {
        invalid.add("longitude", "must be in -180..180");
    }
    invalid.into_result()?;

    // A blank name clears it, as a null does.
    let location_name = match form.location_name {
        Field::Value(name) => Some(name.trim().to_owned()).filter(|n| !n.is_empty()),
        Field::Missing | Field::Null => None,
    };
    let now = store::now();
    let at = now.unix_timestamp();
    let mut tx = state.store.write().await?;
    sqlx::query!(
        "UPDATE account SET location_name = ?, latitude = ?, longitude = ?, updated_at = ?
         WHERE id = ?",
        location_name,
        latitude,
        longitude,
        at,
        ACCOUNT_ID
    )
    .execute(&mut *tx)
    .await?;
    events::record(
        &mut *tx,
        Event {
            action: "settings.updated",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Account,
                id: ACCOUNT_ID,
            }),
            details: events::summary("Updated settings"),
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
        (status = 422, description = "The form has problems.", body = FormErrors),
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
