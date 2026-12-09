//! All five routes are public, so they take `Option<SignedIn>` where they look at the session.

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use axum::routing::get;
use uuid::Uuid;

use super::model::{FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User};
use super::{ApiError, AppState, JsonBody, SignedIn};
use crate::auth::{self, AuthError, FirstUser};

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(
            "/api/session",
            get(get_session).post(sign_in).delete(sign_out),
        )
        .route("/api/setup", get(get_first_run).post(create_first_user))
}

pub fn user_json(user: &auth::User) -> User {
    User {
        name: user.name.clone(),
        email_address: user.email_address.clone(),
        display_name: user.display_name().to_owned(),
    }
}

pub fn auth_failure(err: AuthError) -> ApiError {
    match err {
        AuthError::Invalid(errors) => ApiError::invalid(errors),
        err => ApiError::internal(err),
    }
}

/// The signed-in user
async fn get_session(
    State(state): State<AppState>,
    signed_in: Option<SignedIn>,
) -> Result<Json<SessionInfo>, ApiError> {
    let SignedIn { user, .. } = signed_in.ok_or(ApiError::NotSignedIn)?;
    Ok(Json(SessionInfo {
        user: user_json(&user),
        version: state.config.version.clone(),
    }))
}

/// Sign in
async fn sign_in(
    State(state): State<AppState>,
    headers: axum::http::HeaderMap,
    JsonBody(form): JsonBody<SignInRequest>,
) -> Result<Response, ApiError> {
    let device = crate::api::gate::cookie(&headers, crate::auth::throttle::DEVICE_COOKIE);
    let user = match state
        .auth
        .authenticate(&form.email_address, &form.password, device)
        .await
    {
        Ok(user) => user,
        Err(AuthError::InvalidCredentials) => {
            return Err(ApiError::message(
                StatusCode::UNAUTHORIZED,
                "Try another email address or password.",
            ));
        }
        Err(AuthError::TooManyTries(wait)) => {
            let minutes = wait.whole_minutes() + 1;
            return Err(ApiError::message(
                StatusCode::TOO_MANY_REQUESTS,
                format!(
                    "Too many wrong passwords for this email address: try again in {minutes} minute{}.",
                    if minutes == 1 { "" } else { "s" }
                ),
            ));
        }
        Err(err) => return Err(ApiError::internal(err)),
    };
    let mut response = signed_in(&state, user.id, StatusCode::NO_CONTENT).await?;
    remember_device(&state, &mut response, &user.email_address);
    Ok(response)
}

/// So the sign-in limit never holds this browser back from the address it signed in to.
fn remember_device(state: &AppState, response: &mut Response, email: &str) {
    if let Ok(cookie) = header::HeaderValue::from_str(&state.auth.device_cookie(email)) {
        response.headers_mut().append(header::SET_COOKIE, cookie);
    }
}

/// Sign out
async fn sign_out(
    State(state): State<AppState>,
    signed_in: Option<SignedIn>,
) -> Result<Response, ApiError> {
    if let Some(SignedIn { session, .. }) = signed_in {
        state
            .auth
            .end_session(session.id)
            .await
            .map_err(ApiError::internal)?;
        // Its open streams close too, not at their next reconnect.
        state.live.end_session(session.id);
    }
    Ok((
        StatusCode::NO_CONTENT,
        [(header::SET_COOKIE, state.auth.cleared_cookie())],
    )
        .into_response())
}

/// Whether first run is still open
async fn get_first_run(State(state): State<AppState>) -> Result<Json<FirstRunState>, ApiError> {
    let has_user = state.auth.has_user().await.map_err(ApiError::internal)?;
    Ok(Json(FirstRunState {
        open: !has_user,
        version: state.config.version.clone(),
    }))
}

/// Create the first user and sign in
async fn create_first_user(
    State(state): State<AppState>,
    JsonBody(form): JsonBody<FirstRunRequest>,
) -> Result<Response, ApiError> {
    let created = state
        .auth
        .create_first_user(FirstUser {
            setup_code: form.setup_code,
            name: form.name,
            email_address: form.email_address,
            password: form.password,
        })
        .await;
    let user = match created {
        Ok(user) => user,
        Err(AuthError::FirstRunClosed) => {
            return Err(ApiError::message(
                StatusCode::CONFLICT,
                "Meridian is already set up.",
            ));
        }
        Err(err) => return Err(auth_failure(err)),
    };
    let mut response = signed_in(&state, user.id, StatusCode::CREATED).await?;
    remember_device(&state, &mut response, &user.email_address);
    Ok(response)
}

async fn signed_in(
    state: &AppState,
    user_id: Uuid,
    status: StatusCode,
) -> Result<Response, ApiError> {
    let (session, token) = state
        .auth
        .start_session(user_id)
        .await
        .map_err(ApiError::internal)?;
    let cookie = state.auth.session_cookie(&session, &token);
    Ok((status, [(header::SET_COOKIE, cookie)]).into_response())
}
