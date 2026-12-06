//! The web app: everything Meridian answers that isn't the API.
//!
//! `MERIDIAN_WEB_DIR` is the built app, which [`files`] serves: `index.html`
//! for every page, and the files it loads. A page load with no session
//! cookie is sent to sign in first ([`sign_in`]). Without it, as in
//! development, where Vite serves the app and sends the API here, anything
//! else is a 404.
//!
//! Interface others use: [`Files`], made from the config, and [`serve`], the
//! router's fallback.

mod files;
mod sign_in;

use axum::extract::{Request, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};

pub use self::files::Files;
use crate::api::AppState;

/// The router's fallback: a request no route of the API took.
pub async fn serve(State(state): State<AppState>, request: Request) -> Response {
    let Some(files) = &state.web else {
        return StatusCode::NOT_FOUND.into_response();
    };
    if let Some(redirect) = sign_in::redirect(&request) {
        return redirect;
    }
    files.serve(request).await
}
