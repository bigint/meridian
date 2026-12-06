//! Signing in and out, and first run. All five routes are public: the gate
//! lets them through signed out, so they take `Option<SignedIn>` where they
//! look at the session at all.

use axum::Json;
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{AppendHeaders, IntoResponse, Response};
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;
use uuid::Uuid;

use super::model::{
    ErrorBody, FirstRunRequest, FirstRunState, FormErrors, NotSignedIn, SessionInfo, SignInRequest,
    User,
};
use super::{ApiError, AppState, ClientIp, JsonBody, SignedIn};
use crate::auth::{self, AuthError, DEVICE_COOKIE, FirstUser};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_session, sign_in, sign_out))
        .routes(routes!(get_first_run, create_first_user))
}

/// The user as the API shows them.
pub fn user_json(user: &auth::User) -> User {
    User {
        id: user.id,
        name: user.name.clone(),
        email_address: user.email_address.clone(),
        display_name: user.display_name().to_owned(),
    }
}

/// A form's problems as 422, anything else as 500.
pub fn auth_failure(err: AuthError) -> ApiError {
    match err {
        AuthError::Invalid(errors) => ApiError::invalid(errors),
        err => ApiError::internal(err),
    }
}

/// The signed-in user
#[utoipa::path(
    get,
    path = "/api/session",
    operation_id = "getSession",
    responses(
        (status = 200, description = "Signed in.", body = SessionInfo),
        (status = 401, response = NotSignedIn),
    )
)]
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

/// The known-device cookie's value, from the first `Cookie` header that has
/// one.
fn device_cookie(headers: &HeaderMap) -> Option<&str> {
    headers
        .get_all(header::COOKIE)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .flat_map(|v| v.split(';'))
        .filter_map(|pair| pair.trim().split_once('='))
        .find(|(name, _)| *name == DEVICE_COOKIE)
        .map(|(_, value)| value.trim_matches('"'))
}

/// Sign in
#[utoipa::path(
    post,
    path = "/api/session",
    operation_id = "signIn",
    request_body = SignInRequest,
    responses(
        (status = 204, description = "Signed in; the session cookie is set.",
            headers(("Set-Cookie" = String))),
        (status = 401, description = "Wrong email address or password.", body = ErrorBody),
        (status = 429, description = "Too many attempts.", body = ErrorBody,
            headers(("Retry-After" = String))),
    )
)]
async fn sign_in(
    State(state): State<AppState>,
    ClientIp(client): ClientIp,
    headers: HeaderMap,
    JsonBody(form): JsonBody<SignInRequest>,
) -> Result<Response, ApiError> {
    // A browser that signed in as this user before has its own limit, which
    // strangers can't spend.
    let device = match device_cookie(&headers) {
        Some(cookie) => state
            .auth
            .known_device(cookie, &form.email_address)
            .await
            .map_err(ApiError::internal)?,
        None => None,
    };
    if let Err(retry_after) = state.auth.sign_in_attempt(&client, device.as_ref()) {
        return Err(ApiError::too_many("Try again later.", retry_after));
    }
    let user = match state
        .auth
        .authenticate(&form.email_address, &form.password)
        .await
    {
        Ok(user) => user,
        Err(AuthError::InvalidCredentials) => {
            return Err(ApiError::message(
                StatusCode::UNAUTHORIZED,
                "Try another email address or password.",
            ));
        }
        Err(err) => return Err(ApiError::internal(err)),
    };
    signed_in(&state, user.id, StatusCode::NO_CONTENT).await
}

/// Sign out
#[utoipa::path(
    delete,
    path = "/api/session",
    operation_id = "signOut",
    responses(
        (status = 204, description = "Signed out; the session cookie is cleared.",
            headers(("Set-Cookie" = String))),
    )
)]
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
#[utoipa::path(
    get,
    path = "/api/setup",
    operation_id = "getFirstRun",
    responses(
        (status = 200, description = "First run state.", body = FirstRunState),
    )
)]
async fn get_first_run(State(state): State<AppState>) -> Result<Json<FirstRunState>, ApiError> {
    let has_user = state.auth.has_user().await.map_err(ApiError::internal)?;
    Ok(Json(FirstRunState {
        open: !has_user,
        version: state.config.version.clone(),
    }))
}

/// Create the first user and sign in
#[utoipa::path(
    post,
    path = "/api/setup",
    operation_id = "createFirstUser",
    request_body = FirstRunRequest,
    responses(
        (status = 201, description = "User created; the session cookie is set.",
            headers(("Set-Cookie" = String))),
        (status = 409, description = "A user already exists.", body = ErrorBody),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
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
    signed_in(&state, user.id, StatusCode::CREATED).await
}

/// Starts a session for the user and answers `status` with its cookie and
/// a fresh known-device cookie, since this browser just gave the password.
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
    let session_cookie = state.auth.session_cookie(&session, &token);
    let device_cookie = state
        .auth
        .device_cookie(user_id)
        .await
        .map_err(ApiError::internal)?;
    Ok((
        status,
        AppendHeaders([
            (header::SET_COOKIE, session_cookie),
            (header::SET_COOKIE, device_cookie),
        ]),
    )
        .into_response())
}
