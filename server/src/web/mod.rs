mod files;
mod sign_in;

use axum::extract::{Request, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};

pub use self::files::Files;
use crate::api::AppState;

pub async fn serve(State(state): State<AppState>, request: Request) -> Response {
    let Some(files) = &state.web else {
        return StatusCode::NOT_FOUND.into_response();
    };
    if let Some(redirect) = sign_in::redirect(&request) {
        return redirect;
    }
    files.serve(request).await
}
