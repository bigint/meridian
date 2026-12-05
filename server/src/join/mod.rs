//! Owned by server-live: bringing a server into Meridian. A one-use join
//! token (made by `meridian join-token` or the Servers page) is traded at
//! `POST /agent/join` for the server's row, its place on the mesh (the
//! lowest free mesh index, and node index when it is a node), and an agent
//! token of its own. The mesh is 10.210.0.0/16 for servers and
//! `10.211.<node>.0/24` for each node's containers, over WireGuard on each
//! server's own mesh port.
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

use std::net::{IpAddr, SocketAddr};
use std::time::Duration;

use axum::Router;
use axum::http::HeaderMap;
use axum::http::header::AUTHORIZATION;
use axum::routing::post;
use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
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
    #[error("join: {0}")]
    Invalid(&'static str),
    #[error("join: a server with this machine-id already joined with another key; remove it first")]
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
    /// `<public ip>:<mesh port>` (`[<ip>]:<port>` for IPv6), when the
    /// server has said an address the one it is a peer of can reach.
    pub endpoint: Option<String>,
    /// Its mesh address as a /32, and its container subnet when a node.
    pub allowed_ips: Vec<String>,
}

/// The mesh address of server index `n`: 10.210.<n/256>.<n%256>.
pub fn address(n: i64) -> String {
    format!("10.210.{}.{}", n / 256, n % 256)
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

/// Takes a server out: it leaves the mesh and gives up its indexes, its
/// agent tokens stop working, the builds it claimed fail (its services'
/// running deployments keep serving), and no project names it among its
/// nodes any more (a project that named only it may then use every node). Returns the ids of the agent tokens
/// it revoked, whose open lines the caller hangs up once it commits. Pass
/// the write transaction that records it.
pub async fn delete(
    conn: &mut PgConnection,
    id: i64,
    now: OffsetDateTime,
) -> Result<Vec<i64>, JoinError> {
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
        "UPDATE servers SET deleted_at = $1, mesh_index = NULL, node_index = NULL, updated_at = $2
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
    let revoked = sqlx::query_scalar::<_, i64>(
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

/// The 32 bytes of a WireGuard public key in base64, if `key` is one.
pub(crate) fn wg_key(key: &str) -> Option<[u8; 32]> {
    STANDARD.decode(key).ok()?.try_into().ok()
}

/// A live server as the mesh needs it.
#[derive(sqlx::FromRow)]
struct OnMesh {
    id: i64,
    public_ip: Option<String>,
    mesh_index: Option<i64>,
    node_index: Option<i64>,
    wg_public_key: Option<String>,
    /// From 1 to 65535: the table checks it.
    mesh_port: i32,
}

/// Server `me`'s place on the mesh: its address and port, its container
/// subnet when it is a node, and every other live server with a key as a
/// peer. A server whose key, address or port doesn't parse is left out, so
/// it can't stop every other node's mesh.
pub async fn mesh(store: &Store, me: &Server) -> Result<Mesh, JoinError> {
    if me.deleted_at.is_some() {
        return Err(JoinError::NotFound);
    }
    let index = me.mesh_index.ok_or(JoinError::NotFound)?;
    let servers = sqlx::query_as::<_, OnMesh>(
        "SELECT id, public_ip, mesh_index, node_index, wg_public_key, mesh_port
           FROM servers WHERE deleted_at IS NULL ORDER BY id",
    )
    .fetch_all(store.read())
    .await?;
    let own = servers
        .iter()
        .find(|s| s.id == me.id)
        .ok_or(JoinError::NotFound)?;
    // Always a port: the table checks it.
    let listen_port = u16::try_from(own.mesh_port).map_err(|_| JoinError::NotFound)?;
    let public = own
        .public_ip
        .as_deref()
        .and_then(|ip| ip.parse::<IpAddr>().ok())
        .is_some_and(is_public);
    let peers = servers
        .into_iter()
        .filter(|s| s.id != me.id)
        .filter_map(|s| peer(s, public))
        .collect();
    Ok(Mesh {
        address: format!("{}/16", address(index)),
        listen_port,
        subnet: me.node_index.map(subnet),
        peers,
    })
}

/// Server `s` as a WireGuard peer of a server with a public address when
/// `public`: `None` off the mesh, without a key, or with a key, address or
/// port that doesn't parse. A server with a private address gets no
/// endpoint from one with a public address, which couldn't reach it there:
/// it sits behind NAT, and WireGuard answers it where its keepalive comes
/// from. Between private addresses the endpoint stays, for servers on one
/// LAN.
fn peer(s: OnMesh, public: bool) -> Option<Peer> {
    let index = s.mesh_index?;
    let public_key = s.wg_public_key?;
    if wg_key(&public_key).is_none() {
        tracing::warn!(
            server_id = s.id,
            "mesh: left out a peer whose key isn't a WireGuard key"
        );
        return None;
    }
    let Ok(port) = u16::try_from(s.mesh_port) else {
        tracing::warn!(
            server_id = s.id,
            "mesh: left out a peer whose mesh port isn't a port"
        );
        return None;
    };
    let endpoint = match s.public_ip.as_deref().map(str::parse::<IpAddr>) {
        None => None,
        Some(Ok(ip)) if public && !is_public(ip) => None,
        Some(Ok(ip)) => Some(SocketAddr::new(ip, port).to_string()),
        Some(Err(_)) => {
            tracing::warn!(
                server_id = s.id,
                "mesh: left out a peer whose address isn't an IP"
            );
            return None;
        }
    };
    let mut allowed_ips = vec![format!("{}/32", address(index))];
    if let Some(node) = s.node_index {
        allowed_ips.push(subnet(node));
    }
    Some(Peer {
        public_key,
        endpoint,
        allowed_ips,
    })
}

/// Whether `ip` is reached across the internet: not a private, shared
/// (CGNAT), link-local or loopback address.
fn is_public(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let [a, b, ..] = v4.octets();
            let shared = a == 100 && (64..128).contains(&b);
            !(v4.is_private() || shared || v4.is_link_local() || v4.is_loopback())
        }
        IpAddr::V6(v6) => !(v6.is_unique_local() || v6.is_unicast_link_local() || v6.is_loopback()),
    }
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
