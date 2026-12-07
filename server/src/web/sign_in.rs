//! Only looks for the cookie: whether a session is real is the API's to say.

use axum::extract::Request;
use axum::http::header::{ACCEPT, COOKIE, LOCATION};
use axum::http::{HeaderValue, Method, StatusCode};
use axum::response::{IntoResponse, Response};
use url::form_urlencoded::byte_serialize;

use crate::auth::sessions::COOKIE as SESSION_COOKIE;

const OPEN: [&str; 2] = ["/sign-in", "/setup"];

pub fn redirect(request: &Request) -> Option<Response> {
    let path = request.uri().path();
    if request.method() != Method::GET
        || OPEN.contains(&path)
        || path.starts_with("/assets/")
        || !accepts_html(request)
        || has_session(request)
    {
        return None;
    }
    let here = request
        .uri()
        .path_and_query()
        .map_or(path, |pq| pq.as_str());
    let to = format!(
        "/sign-in?return_to={}",
        byte_serialize(here.as_bytes()).collect::<String>()
    );
    let location = HeaderValue::from_str(&to).ok()?;
    Some((StatusCode::SEE_OTHER, [(LOCATION, location)]).into_response())
}

fn accepts_html(request: &Request) -> bool {
    request
        .headers()
        .get_all(ACCEPT)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .any(|value| value.contains("text/html"))
}

fn has_session(request: &Request) -> bool {
    request
        .headers()
        .get_all(COOKIE)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(';'))
        .filter_map(|pair| pair.split_once('='))
        .any(|(name, _)| name.trim() == SESSION_COOKIE)
}
