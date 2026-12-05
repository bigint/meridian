//! Owned by server-live: bringing a server into Meridian. A one-use join
//! token (made by `meridian join-token` or the Servers page) is traded at
//! `POST /agent/join` for the server's row, its node index when it is a node
//! (the lowest free one), and an agent token of its own. Servers reach each
//! other at their tailnet names; each node's containers have
//! `10.211.<node>.0/24`, which the node advertises to the tailnet as a
//! subnet route.
//!
//! Interface others use, all implemented here already:
//! - [`valid_roles`], [`valid_added_roles`], [`create_token`],
//!   [`TOKEN_TTL`]: the CLI and the join-token endpoint.
//! - [`delete`] and [`JoinError::NotFound`]: the delete-server endpoint.
//! - [`server_for`]: the live server whose agent token a request carries,
//!   for `/agent/desired`, `/agent/reports` and `/agent/builds/*`.
//! - [`subnet`]: a node's container subnet, for `/agent/desired` and the
//!   server page.
//!
//! - [`bearer`]: the bearer token of an agent's request.
//!
//! Routes: `POST /agent/join` in [`routes`], outside `openapi.yaml`.

mod admit;
mod handler;

use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::http::HeaderMap;
use axum::http::header::AUTHORIZATION;
use axum::routing::post;
use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;

use self::admit::join;
pub(crate) use self::handler::answer as json_line;
use crate::agents;
use crate::api::AppState;
use crate::events::EventError;
use crate::servers::{self, Role, Server};
use crate::store::Store;

/// How long a join token works.
pub const TOKEN_TTL: Duration = Duration::from_hours(1);
/// How many container subnets 10.211.0.0/16 holds: 1 to 254.
pub const MAX_NODES: i64 = 254;
/// Starts every join token, after which come 40 base58 characters.
pub const TOKEN_PREFIX: &str = "meridian_join_";
/// The error, and the build log's last line, of a build whose builder was
/// deleted.
pub const REMOVED_BUILDER: &str = "The builder was removed.";

#[derive(Debug, thiserror::Error)]
pub enum JoinError {
    #[error("join: this join line has been used or has expired; make a new one")]
    Gone,
    #[error("join: {0}")]
    Invalid(&'static str),
    #[error(
        "join: a server with this machine-id, or this Tailscale node, already joined as another machine; remove it first"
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
    #[error("join")]
    Event(#[from] EventError),
}

/// What is wrong with a list of roles.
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

/// Node index `k`'s container subnet: `10.211.<k>.0/24`.
pub fn subnet(k: i64) -> String {
    format!("10.211.{k}.0/24")
}

/// The roles `words` name: at least one, each of control, builder or node,
/// none twice.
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

/// [`valid_roles`] for a server added from Meridian's pages: a builder, a
/// node or both. The control server runs Meridian itself, so it is set up on
/// its host with `install.sh --role control`, never added here.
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

/// Makes a one-use join token for a server with `roles` (from
/// [`valid_roles`]) and returns it. Only its digest is stored. Pass the
/// write transaction that records it.
pub async fn create_token(
    conn: &mut PgConnection,
    roles: &[Role],
    now: OffsetDateTime,
) -> Result<String, JoinError> {
    let words: Vec<&str> = roles.iter().map(|r| r.as_str()).collect();
    let roles = valid_roles(&words)?;
    // Expired tokens, used or not, are of no more use: each new one clears
    // them out, so the table holds at most an hour's worth.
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

/// Takes a server out: it gives up its node index (which is remembered, for
/// its machine joining again), its agent tokens stop working, the builds it
/// claimed fail (its services' running deployments keep serving), and no
/// project names it among its nodes any more (a project that named only it
/// may then use every node). Returns the ids of the agent tokens
/// it revoked, whose open lines the caller hangs up once it commits. Pass
/// the write transaction that records it.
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
        "UPDATE servers SET deleted_at = $1, node_index = NULL,
           former_node_index = node_index, updated_at = $2
         WHERE id = $3",
    )
    .bind(now)
    .bind(now)
    .bind(id)
    .execute(&mut *conn)
    .await?;
    sqlx::query("DELETE FROM project_nodes WHERE server_id = $1")
        .bind(id)
        .execute(&mut *conn)
        .await?;
    let last_line = format!("{REMOVED_BUILDER}\n");
    sqlx::query(
        "UPDATE deployments SET status = 'failed', error = $1, build_log = build_log || $2,
           finished_at = $3
         WHERE status = 'building' AND builder_id = $4",
    )
    .bind(REMOVED_BUILDER)
    .bind(last_line)
    .bind(now)
    .bind(id)
    .execute(&mut *conn)
    .await?;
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

/// The live server whose agent token `headers` carry as a bearer token;
/// `None` for no token, an unknown or revoked one, one bound to no server,
/// or a deleted server.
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

/// The bearer token `headers` carry: `Authorization: Bearer <token>`, the
/// scheme in any case, the token trimmed. `None` without one.
pub fn bearer(headers: &HeaderMap) -> Option<&str> {
    let value = headers.get(AUTHORIZATION)?.to_str().ok()?;
    let (scheme, token) = value.split_once(' ')?;
    scheme.eq_ignore_ascii_case("bearer").then(|| token.trim())
}

/// `POST /agent/join`.
pub fn routes() -> Router<AppState> {
    Router::new().route("/agent/join", post(handler::serve))
}
