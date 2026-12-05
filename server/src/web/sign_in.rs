//! Sends a browser with no session cookie to the sign-in page, to come back
//! where it was going. It only looks for the cookie: whether a session is
//! real is the API's to say, and a page whose session ended goes to sign in
//! when its first read answers 401.

use axum::extract::Request;
use axum::http::header::{ACCEPT, COOKIE, LOCATION};
use axum::http::{HeaderValue, Method, StatusCode};
use axum::response::{IntoResponse, Response};
use url::form_urlencoded::byte_serialize;

use crate::auth::sessions::COOKIE as SESSION_COOKIE;

/// Pages a visitor with no session may open.
const OPEN: [&str; 2] = ["/sign-in", "/setup"];

/// A 303 to `/sign-in?return_to=<path and query>` for a page load with no
/// session cookie; `None` for anything else: another method, a request for
/// something that isn't a page (it doesn't accept HTML), the hashed files,
/// and the pages open to all.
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

/// Whether the request is a page load: its `Accept` names HTML.
fn accepts_html(request: &Request) -> bool {
    request
        .headers()
        .get_all(ACCEPT)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .any(|value| value.contains("text/html"))
}

/// Whether any `Cookie` header carries the session cookie.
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
