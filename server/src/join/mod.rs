mod admit;
mod handler;

use std::net::{IpAddr, SocketAddr};
use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::http::HeaderMap;
use axum::http::header::AUTHORIZATION;
use axum::routing::post;
use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;

pub use self::admit::enter_mesh;
use self::admit::join;
pub(crate) use self::handler::answer as json_line;
use crate::agents;
use crate::api::AppState;
use crate::deployments::build_log;
use crate::servers::{self, Role, Server};
use crate::store::Store;

pub const TOKEN_TTL: Duration = Duration::from_hours(1);
// The `/22`s of 10.0.0.0/8 past the first.
pub const MAX_NODES: i64 = 16383;
pub const TOKEN_PREFIX: &str = "meridian_join_";
pub const REMOVED_BUILDER: &str = "The builder was removed.";

#[derive(Debug, thiserror::Error)]
pub enum JoinError {
    #[error("join: this join line has been used or has expired; make a new one")]
    Gone,
    #[error("join: {0}")]
    Invalid(&'static str),
    #[error(
        "join: a server with this machine-id, or this mesh key, already joined as another machine; remove it first"
    )]
    Taken,
    #[error(
        "join: the server with this machine-id is still reporting; stop its agent for ten minutes, or remove it first"
    )]
    Reporting,
    #[error("join: Meridian has no room for another server of this kind")]
    Full,
    #[error("join: no such server")]
    NotFound,
    #[error(transparent)]
    Roles(#[from] RoleError),
    #[error("join")]
    Store(#[from] sqlx::Error),
    #[error("join")]
    AgentToken(#[from] agents::AgentTokenError),
}

#[derive(Debug, PartialEq, Eq, thiserror::Error)]
pub enum RoleError {
    #[error("pick at least one role")]
    None,
    #[error("{0:?} isn't a role: use control, builder or node")]
    Unknown(String),
    #[error("{0} is listed twice")]
    Twice(String),
    #[error("{0:?} isn't a role here: use builder or node")]
    NotHere(String),
}

// Node 1 gets `10.0.4.0/22`, node 64 `10.1.0.0/22`.
pub fn subnet(k: i64) -> String {
    format!("10.{}.{}.0/22", k >> 6, (k & 63) << 2)
}

pub fn valid_roles<S: AsRef<str>>(words: &[S]) -> Result<Vec<Role>, RoleError> {
    if words.is_empty() {
        return Err(RoleError::None);
    }
    let mut roles = Vec::with_capacity(words.len());
    for word in words {
        let word = word.as_ref();
        let role = Role::parse(word).ok_or_else(|| RoleError::Unknown(word.to_owned()))?;
        if roles.contains(&role) {
            return Err(RoleError::Twice(word.to_owned()));
        }
        roles.push(role);
    }
    Ok(roles)
}

// The control server runs Meridian itself, so it is never added from the pages.
pub fn valid_added_roles<S: AsRef<str>>(words: &[S]) -> Result<Vec<Role>, RoleError> {
    if let Some(word) = words
        .iter()
        .map(AsRef::as_ref)
        .find(|w| !matches!(Role::parse(w), Some(Role::Builder | Role::Node)))
    {
        return Err(RoleError::NotHere(word.to_owned()));
    }
    valid_roles(words)
}

pub async fn create_token(
    conn: &mut PgConnection,
    roles: &[Role],
    now: OffsetDateTime,
) -> Result<String, JoinError> {
    let words: Vec<&str> = roles.iter().map(|r| r.as_str()).collect();
    let roles = valid_roles(&words)?;
    // Each new token clears expired ones, so the table holds at most an hour's worth.
    sqlx::query("DELETE FROM join_tokens WHERE expires_at <= $1")
        .bind(now)
        .execute(&mut *conn)
        .await?;
    let token = agents::generate(TOKEN_PREFIX);
    let digest = agents::digest(&token).to_vec();
    let roles = Json(roles);
    let expires = now + TOKEN_TTL;
    sqlx::query(
        "INSERT INTO join_tokens (digest, roles, expires_at, created_at) VALUES ($1, $2, $3, $4)",
    )
    .bind(digest)
    .bind(roles)
    .bind(expires)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    Ok(token)
}

// The caller hangs up the returned tokens' open lines once it commits.
pub async fn delete(
    conn: &mut PgConnection,
    id: Uuid,
    now: OffsetDateTime,
) -> Result<Vec<Uuid>, JoinError> {
    let live = sqlx::query_scalar::<_, bool>(
        "SELECT deleted_at IS NULL AS live FROM servers WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(&mut *conn)
    .await?;
    if live != Some(true) {
        return Err(JoinError::NotFound);
    }
    sqlx::query(
        "UPDATE servers SET deleted_at = $1, node_index = NULL, mesh_index = NULL,
           former_node_index = node_index, updated_at = $2
         WHERE id = $3",
    )
    .bind(now)
    .bind(now)
    .bind(id)
    .execute(&mut *conn)
    .await?;
    sqlx::query("DELETE FROM service_nodes WHERE server_id = $1")
        .bind(id)
        .execute(&mut *conn)
        .await?;
    let last_line = format!("{REMOVED_BUILDER}\n");
    let failed = sqlx::query_scalar::<_, Uuid>(
        "UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND builder_id = $3
         RETURNING id",
    )
    .bind(REMOVED_BUILDER)
    .bind(now)
    .bind(id)
    .fetch_all(&mut *conn)
    .await?;
    build_log::append(&mut *conn, &failed, &last_line).await?;
    let revoked = sqlx::query_scalar::<_, Uuid>(
        "UPDATE agent_tokens SET revoked_at = $1, updated_at = $2
         WHERE server_id = $3 AND revoked_at IS NULL
         RETURNING id",
    )
    .bind(now)
    .bind(now)
    .bind(id)
    .fetch_all(&mut *conn)
    .await?;
    Ok(revoked)
}

pub async fn server_for(headers: &HeaderMap, store: &Store) -> Result<Option<Server>, JoinError> {
    let Some(token) = bearer(headers) else {
        return Ok(None);
    };
    let Some(server_id) = agents::find(store.read(), token)
        .await?
        .and_then(|t| t.server_id)
    else {
        return Ok(None);
    };
    Ok(servers::get(store.read(), server_id)
        .await?
        .filter(|s| s.deleted_at.is_none()))
}

/// The connection's peer, which [`crate::listen`] puts on every request.
#[derive(Debug, Clone, Copy)]
pub struct Peer(pub Option<SocketAddr>);

impl<S: Send + Sync> axum::extract::FromRequestParts<S> for Peer {
    type Rejection = std::convert::Infallible;

    fn from_request_parts(
        parts: &mut axum::http::request::Parts,
        _state: &S,
    ) -> impl Future<Output = Result<Self, Self::Rejection>> {
        std::future::ready(Ok(Self(
            parts
                .extensions
                .get::<axum::extract::ConnectInfo<SocketAddr>>()
                .map(|info| info.0),
        )))
    }
}

/// Where a request came from: what the HTTPS in front says, else the connection's peer. Only
/// pairs servers behind one NAT, so a server lying about itself only misleads its own peers.
pub fn client_ip(headers: &HeaderMap, peer: Option<SocketAddr>) -> Option<IpAddr> {
    let said = |name: &str| {
        let value = headers.get(name)?.to_str().ok()?;
        value.split(',').next()?.trim().parse::<IpAddr>().ok()
    };
    said("cf-connecting-ip")
        .or_else(|| said("x-forwarded-for"))
        .or_else(|| peer.map(|peer| peer.ip()))
        .map(|ip| match ip {
            IpAddr::V6(v6) => v6.to_ipv4_mapped().map_or(ip, IpAddr::V4),
            IpAddr::V4(_) => ip,
        })
        // A proxy on Meridian's own server that says nothing: every server would look alike.
        .filter(|ip| !ip.is_loopback() && !ip.is_unspecified())
}

pub fn bearer(headers: &HeaderMap) -> Option<&str> {
    let value = headers.get(AUTHORIZATION)?.to_str().ok()?;
    let (scheme, token) = value.split_once(' ')?;
    scheme.eq_ignore_ascii_case("bearer").then(|| token.trim())
}

pub fn routes() -> Router<AppState> {
    Router::new().route("/agent/join", post(handler::serve))
}
