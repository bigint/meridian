//! Owned by server-live: bringing a server into Meridian. A one-use join
//! token (made by `meridian join-token` or the Servers page) is traded at
//! `POST /agent/join` for the server's row, its place on the mesh (the
//! lowest free mesh index, and node index when it is a node), and an agent
//! token of its own. The mesh is 10.210.0.0/16 for servers and
//! 10.211.<node>.0/24 for each node's containers, over WireGuard on 51820.
//!
//! Interface others use, all implemented here already:
//! - [`valid_roles`], [`valid_added_roles`], [`create_token`],
//!   [`TOKEN_TTL`]: the CLI and the join-token endpoint.
//! - [`delete`] and [`JoinError::NotFound`]: the delete-server endpoint.
//! - [`mesh`]: a server's place on the mesh, for `/agent/desired` (the
//!   desired-state owner turns [`Mesh`] into the wire type in
//!   `meridian-proto`).
//! - [`server_for`]: the live server whose agent token a request carries,
//!   for `/agent/desired`, `/agent/reports` and `/agent/builds/*`.
//! - [`address`], [`subnet`]: mesh addresses, for the server page and image
//!   references.
//!
//! - [`bearer`]: the bearer token of an agent's request.
//!
//! Routes: `POST /agent/join` in [`routes`], outside `openapi.yaml`.

mod admit;
mod handler;

use std::time::Duration;

use axum::Router;
use axum::http::HeaderMap;
use axum::http::header::AUTHORIZATION;
use axum::routing::post;
use sqlx::types::Json;
use time::OffsetDateTime;

pub use self::admit::join;
pub(crate) use self::handler::answer as json_line;
use crate::agents;
use crate::api::AppState;
use crate::events::EventError;
use crate::servers::{self, Role, Server};
use crate::store::Store;

/// How long a join token works.
pub const TOKEN_TTL: Duration = Duration::from_hours(1);
/// Where every server's WireGuard listens.
pub const LISTEN_PORT: u16 = 51820;
/// How many container subnets 10.211.0.0/16 holds: 1 to 254.
pub const MAX_NODES: i64 = 254;
/// How many addresses 10.210.0.0/16 holds, past .0.0.
pub const MAX_SERVERS: i64 = 65534;
/// Starts every join token, after which come 40 base58 characters.
pub const TOKEN_PREFIX: &str = "meridian_join_";
/// The error, and the build log's last line, of a build whose builder was
/// deleted.
pub const REMOVED_BUILDER: &str = "The builder was removed.";

#[derive(Debug, thiserror::Error)]
pub enum JoinError {
    #[error("join: this join line has been used or has expired; make a new one")]
    Gone,
    #[error("join: a server with this machine-id already joined with another key; remove it first")]
    Taken,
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

/// A server's place on the mesh.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Mesh {
    /// Its address with the mesh's prefix, such as `10.210.0.3/16`.
    pub address: String,
    pub listen_port: u16,
    /// Its container subnet when it is a node, such as `10.211.2.0/24`.
    pub subnet: Option<String>,
    /// Every other live server with a key, in server order.
    pub peers: Vec<Peer>,
}

/// Another server, as a WireGuard peer.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Peer {
    pub public_key: String,
    /// `<public ip>:51820`, when the server has said its public address.
    pub endpoint: Option<String>,
    /// Its mesh address as a /32, and its container subnet when a node.
    pub allowed_ips: Vec<String>,
}

/// The mesh address of server index `n`: 10.210.<n/256>.<n%256>.
pub fn address(n: i64) -> String {
    format!("10.210.{}.{}", n / 256, n % 256)
}

/// Node index `k`'s container subnet: 10.211.<k>.0/24.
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
/// [`valid_roles`]) and returns it. Only its digest is stored.
pub async fn create_token(
    store: &Store,
    roles: &[Role],
    now: OffsetDateTime,
) -> Result<String, JoinError> {
    let words: Vec<&str> = roles.iter().map(|r| r.as_str()).collect();
    let roles = valid_roles(&words)?;
    let token = agents::generate(TOKEN_PREFIX);
    let digest = agents::digest(&token).to_vec();
    let roles = Json(roles);
    let expires = (now + TOKEN_TTL).unix_timestamp();
    let at = now.unix_timestamp();
    let mut tx = store.write().await?;
    sqlx::query!(
        "INSERT INTO join_tokens (digest, roles, expires_at, created_at) VALUES (?, ?, ?, ?)",
        digest,
        roles,
        expires,
        at
    )
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(token)
}

/// Takes a server out: it leaves the mesh and gives up its indexes, its
/// agent tokens stop working, and the builds it claimed fail (its services'
/// running deployments keep serving).
pub async fn delete(store: &Store, id: i64, now: OffsetDateTime) -> Result<(), JoinError> {
    let at = now.unix_timestamp();
    let mut tx = store.write().await?;
    let live = sqlx::query_scalar!(
        r#"SELECT deleted_at IS NULL AS "live: bool" FROM servers WHERE id = ?"#,
        id
    )
    .fetch_optional(&mut *tx)
    .await?;
    if live != Some(true) {
        return Err(JoinError::NotFound);
    }
    sqlx::query!(
        "UPDATE servers SET deleted_at = ?, mesh_index = NULL, node_index = NULL, updated_at = ?
         WHERE id = ?",
        at,
        at,
        id
    )
    .execute(&mut *tx)
    .await?;
    let last_line = format!("{REMOVED_BUILDER}\n");
    sqlx::query!(
        "UPDATE deployments SET status = 'failed', error = ?, build_log = build_log || ?,
           finished_at = ?
         WHERE status = 'building' AND builder_id = ?",
        REMOVED_BUILDER,
        last_line,
        at,
        id
    )
    .execute(&mut *tx)
    .await?;
    sqlx::query!(
        "UPDATE agent_tokens SET revoked_at = ?, updated_at = ?
         WHERE server_id = ? AND revoked_at IS NULL",
        at,
        at,
        id
    )
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(())
}

/// Server `id`'s place on the mesh: its address, its container subnet when
/// it is a node, and every other live server with a key as a peer.
pub async fn mesh(store: &Store, id: i64) -> Result<Mesh, JoinError> {
    let me = servers::get(store.read(), id)
        .await?
        .filter(|s| s.deleted_at.is_none())
        .ok_or(JoinError::NotFound)?;
    let index = me.mesh_index.ok_or(JoinError::NotFound)?;
    let peers = servers::live(store.read())
        .await?
        .into_iter()
        .filter(|s| s.id != id)
        .filter_map(|s| {
            let index = s.mesh_index?;
            let public_key = s.wg_public_key?;
            let mut allowed_ips = vec![format!("{}/32", address(index))];
            if let Some(node) = s.node_index {
                allowed_ips.push(subnet(node));
            }
            Some(Peer {
                public_key,
                endpoint: s.public_ip.map(|ip| format!("{ip}:{LISTEN_PORT}")),
                allowed_ips,
            })
        })
        .collect();
    Ok(Mesh {
        address: format!("{}/16", address(index)),
        listen_port: LISTEN_PORT,
        subnet: me.node_index.map(subnet),
        peers,
    })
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
