//! A missing `assets/` file is a 404, never `index.html`: HTML in place of an old tab's script fails more strangely.

use std::convert::Infallible;
use std::path::Path;

use axum::BoxError;
use axum::body::{Body, Bytes, HttpBody};
use axum::extract::Request;
use axum::http::header::{CACHE_CONTROL, CONTENT_SECURITY_POLICY, CONTENT_TYPE};
use axum::http::{HeaderValue, Method, StatusCode};
use axum::response::{IntoResponse, Response};
use tower::{Layer as _, Service, ServiceExt as _};
use tower_http::compression::CompressionLayer;
use tower_http::services::{ServeDir, ServeFile};

// The theme script is a file because scripts come from this origin only.
const POLICY: HeaderValue = HeaderValue::from_static(
    "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https://gravatar.com; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'",
);
const IMMUTABLE: HeaderValue = HeaderValue::from_static("public, max-age=31536000, immutable");
const NO_CACHE: HeaderValue = HeaderValue::from_static("no-cache");

#[derive(Clone, Debug)]
pub struct Files {
    assets: ServeDir,
    site: ServeDir<ServeFile>,
}

impl Files {
    pub fn new(dir: &Path) -> Self {
        Self {
            assets: ServeDir::new(dir).append_index_html_on_directories(false),
            site: ServeDir::new(dir)
                .append_index_html_on_directories(false)
                .fallback(ServeFile::new(dir.join("index.html"))),
        }
    }

    pub async fn serve(&self, request: Request) -> Response {
        if !matches!(*request.method(), Method::GET | Method::HEAD) {
            return not_found();
        }
        let asset = request.uri().path().starts_with("/assets/");
        let mut response = if asset {
            let response = respond(self.assets.clone(), request).await;
            if response.status() == StatusCode::NOT_FOUND {
                return not_found();
            }
            response
        } else {
            respond(self.site.clone(), request).await
        };
        let cache = if asset && response.status().is_success() {
            IMMUTABLE
        } else {
            NO_CACHE
        };
        let headers = response.headers_mut();
        headers.insert(CACHE_CONTROL, cache);
        headers.insert(CONTENT_SECURITY_POLICY, POLICY);
        response
    }
}

async fn respond<S, B>(service: S, request: Request) -> Response
where
    S: Service<Request, Response = axum::http::Response<B>, Error = Infallible> + Send + 'static,
    S::Future: Send,
    B: HttpBody<Data = Bytes> + Send + 'static,
    B::Error: Into<BoxError> + Send,
{
    match CompressionLayer::new()
        .layer(service)
        .oneshot(request)
        .await
    {
        Ok(response) => response.map(Body::new),
        Err(never) => match never {},
    }
}

fn not_found() -> Response {
    let mut response = (
        StatusCode::NOT_FOUND,
        [(CONTENT_TYPE, "text/plain")],
        "Not found",
    )
        .into_response();
    response
        .headers_mut()
        .insert(CONTENT_SECURITY_POLICY, POLICY);
    response
}
