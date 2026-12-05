//! The web app: everything Meridian answers that isn't the API.
//!
//! In production `MERIDIAN_WEB_DIR` is the built app, which [`files`] serves:
//! `index.html` for every page, and the files it loads. Without it, as in
//! development, [`proxy`] hands each request to the dev server at
//! `MERIDIAN_WEB_ADDR`. Either way a page load with no session cookie is
//! sent to sign in first ([`sign_in`]).
//!
//! Interface others use: [`Web`], made from the config, and [`serve`], the
//! router's fallback.

mod files;
mod proxy;
mod sign_in;

use std::path::Path;

use axum::extract::{Request, State};
use axum::response::Response;

use self::files::Files;
use self::proxy::DevProxy;
use crate::api::AppState;
use crate::config::Config;

/// Where the web app comes from. Cloning it is cheap.
#[derive(Clone, Debug)]
pub enum Web {
    /// The built app's folder.
    Files(Files),
    /// The dev server.
    Dev(DevProxy),
}

impl Web {
    pub fn from_config(config: &Config) -> Self {
        if config.web_dir.is_empty() {
            Self::Dev(DevProxy::new(&config.web_addr))
        } else {
            Self::Files(Files::new(Path::new(&config.web_dir)))
        }
    }
}

/// The router's fallback: a request no route of the API took.
pub async fn serve(State(state): State<AppState>, request: Request) -> Response {
    if let Some(redirect) = sign_in::redirect(&request) {
        return redirect;
    }
    match &state.web {
        Web::Files(files) => files.serve(request).await,
        Web::Dev(proxy) => proxy.forward(request, state.config.https).await,
    }
}
