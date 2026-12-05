//! The contract between Meridian and `meridian-node`: the desired state a server
//! pulls from `GET /agent/desired` and the reports it sends to
//! `POST /agent/reports`. Beside it, the join a new server makes at
//! `POST /agent/join`, which the installer sends, not `meridian-node`.
//!
//! The desired state is served with its [`Desired::revision`] as the ETag,
//! quoted ([`etag`]); a node sends back the one it has in `If-None-Match` and
//! gets a 304 while nothing changed.

mod digest;

use std::collections::BTreeMap;
use std::fmt;
use std::net::IpAddr;
use std::time::Duration;

use serde::{Deserialize, Serialize};

/// Where a node pulls its desired state.
pub const DESIRED_PATH: &str = "/agent/desired";
/// Where a node sends its unit reports.
pub const REPORTS_PATH: &str = "/agent/reports";

/// The largest desired state a node reads.
pub const MAX_DESIRED_BYTES: usize = 8 << 20;
/// The largest report Meridian reads.
pub const MAX_REPORT_BYTES: usize = 1 << 20;
/// The longest unit key Meridian takes in a report.
pub const MAX_KEY_BYTES: usize = 100;
/// The most of a [`UnitReport::error`] a node sends and Meridian keeps;
/// longer errors are cut between characters.
pub const MAX_ERROR_BYTES: usize = 4 << 10;

/// How long meridian-node lets an image pull take.
pub const PULL_TIMEOUT: Duration = Duration::from_mins(10);
/// The longest health check timeout a service may set: the proxy waits
/// this long, at most, for a new container to answer before it switches.
pub const MAX_HEALTH_TIMEOUT: Duration = Duration::from_mins(10);
/// The longest meridian-node goes without a word to Meridian while it
/// applies one unit: from the report that starts the unit to the one that
/// starts the next, or ends the pass. That is the image's pull, at most
/// [`PULL_TIMEOUT`], the proxy's health check, at most
/// [`MAX_HEALTH_TIMEOUT`], and three minutes for the rest: the switch and
/// drain (two minutes at most), stopping the old containers (30 seconds
/// each) and Docker's other calls. Meridian counts a node busy for this
/// long after it reported starting a unit, and doesn't time a deployment
/// out while one of its nodes is busy: the node applies its units one at a
/// time, so it comes to that deployment's after.
pub const UNIT_TIMEOUT: Duration =
    Duration::from_secs(PULL_TIMEOUT.as_secs() + MAX_HEALTH_TIMEOUT.as_secs() + 3 * 60);

/// The proxy's mesh listener: other nodes' proxies send the requests for this
/// node's services here, and it serves only this node's own.
pub const PROXY_MESH_PORT: u16 = 8081;

/// The UDP port every server's WireGuard listens on, and the others reach it
/// at by its tailnet name. Each server has a tailnet address of its own, so
/// one port does for all of them: no router forwards a port to any.
pub const MESH_PORT: u16 = 51820;

/// The longest tailnet name Meridian takes: DNS's limit.
const MAX_TAILNET_NAME: usize = 253;

/// `name` as Meridian keeps a server's tailnet name, its MagicDNS name such
/// as `edge-blr-01.example.ts.net`: lowercase, without the trailing dot.
/// `None` when it isn't a DNS name of at least two labels.
pub fn tailnet_name(name: &str) -> Option<String> {
    let name = name.trim().trim_end_matches('.').to_ascii_lowercase();
    let label = |l: &str| {
        (1..=63).contains(&l.len())
            && !l.starts_with('-')
            && !l.ends_with('-')
            && l.bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    };
    (name.len() <= MAX_TAILNET_NAME && name.contains('.') && name.split('.').all(label))
        .then_some(name)
}

/// The zone of services' private names: `<service>.meridian.internal`.
pub const PRIVATE_ZONE: &str = "meridian.internal";

/// A service's private name: `<service>.meridian.internal`. It is the same
/// in every project: a container resolves it to a copy of the service of
/// that name in its own project, and never to another project's. A service
/// name is already a DNS label.
pub fn private_domain(service: &str) -> String {
    format!("{service}.{PRIVATE_ZONE}")
}

/// The Docker volume that holds a service's data on the node it runs on:
/// `meridian-svc-<service>`.
pub fn volume_name(service: i64) -> String {
    format!("meridian-svc-{service}")
}

/// The ETag of a desired state: its revision, quoted. A node keeps the bare
/// revision and sends this in `If-None-Match`.
pub fn etag(revision: &str) -> String {
    format!("\"{revision}\"")
}

/// What a server should be running, as `GET /agent/desired` serves it.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Desired {
    /// [`Desired::compute_revision`] of the rest; also the ETag.
    pub revision: String,
    /// The server it is for. One deleted and joined again is a new server
    /// to Meridian, which has none of what the old one reported.
    pub server: i64,
    pub mesh: Mesh,
    /// The tunnel connector this server runs; none on a server that serves
    /// no traffic.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tunnel: Option<Tunnel>,
    /// Where each domain served on another node goes: that node's proxy, at
    /// its mesh listener. A request for one can reach this node through the
    /// shared tunnel.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub routes: BTreeMap<String, Vec<String>>,
    /// The addresses other nodes' proxies forward from: each other live
    /// node's proxy's own, which containers keep over the mesh, and a
    /// control node's mesh address, which its proxy's traffic from
    /// Meridian's own network leaves with. This node's proxy believes
    /// forwarding headers on its mesh listener only from these.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub proxy_peers: Vec<IpAddr>,
    /// Where each service has a copy running on another node, by project,
    /// then by service name, the first label of its private name,
    /// [`private_domain`]: its containers' addresses there, on those nodes'
    /// container subnets, which every container reaches over the mesh. The
    /// node's own copy, when it runs one, goes first in its answers; these
    /// are for the rest, and for a service that runs on one node only.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub internal: BTreeMap<i64, BTreeMap<String, Vec<IpAddr>>>,
    pub units: Vec<Unit>,
    /// Keys of units this server should remove.
    pub remove: Vec<String>,
    /// Services that were deleted: this server deletes each one's volume,
    /// [`volume_name`], with the data in it, once no container uses it.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub drop_volumes: Vec<i64>,
}

/// The Cloudflare Tunnel every node runs a connector of, beside the proxy.
/// Cloudflare holds its configuration, which sends every request to the proxy's
/// tunnel listener on whichever node it reached.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Tunnel {
    /// The connector's token: a secret, never logged.
    pub token: String,
}

impl fmt::Debug for Tunnel {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Tunnel")
            .field("token", &"<redacted>")
            .finish()
    }
}

/// This server's place on Meridian's WireGuard mesh.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Mesh {
    /// This server's mesh address with the mesh's prefix: `10.210.0.5/16`.
    /// Empty for a server that is no longer on the mesh.
    pub address: String,
    /// This node's container subnet, `10.211.3.0/24`; empty on a server that
    /// runs no units.
    pub subnet: String,
    /// Where this server's WireGuard listens: [`MESH_PORT`].
    pub listen_port: u16,
    /// Every other server on the mesh, in server order.
    pub peers: Vec<Peer>,
}

/// Another server on the mesh.
#[derive(Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Peer {
    /// Its WireGuard public key, base64.
    pub public_key: String,
    /// The 32-byte key this pair of servers mixes into every handshake,
    /// base64: WireGuard's own key exchange is X25519 alone, and this keeps
    /// the tunnel's traffic safe if that curve falls.
    pub preshared_key: String,
    /// `<tailnet name>:<mesh port>`, which this server resolves through
    /// MagicDNS, so the mesh runs over the tailnet; empty while Meridian
    /// knows no tailnet name of it, so it is reached where it first speaks
    /// from.
    pub endpoint: String,
    /// Its `/32` mesh address, and its container subnet if it is a node.
    pub allowed_ips: Vec<String>,
}

/// Leaves the preshared key out.
impl fmt::Debug for Peer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Peer")
            .field("public_key", &self.public_key)
            .field("preshared_key", &"<redacted>")
            .field("endpoint", &self.endpoint)
            .field("allowed_ips", &self.allowed_ips)
            .finish()
    }
}

/// A service's copy on one node, resolved by Meridian: everything
/// `meridian-node` needs to run it. A service runs a copy on every node its
/// project may use, or, with a volume or when it asks to, on one node.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Unit {
    /// `svc-<service>-0`.
    pub key: String,
    pub project: i64,
    pub service: i64,
    pub deployment: i64,
    /// The image to run: `repo:tag@sha256:…`, built here or pinned by
    /// Meridian to the digest its tag named when it was deployed.
    pub image: String,
    /// The command, in place of the image's; empty keeps the image's.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub command: Vec<String>,
    /// The container's environment, the service's variables included: its
    /// values are secrets, never logged.
    pub env: BTreeMap<String, String>,
    pub port: u16,
    /// The domains the proxy routes to it; none for a private service.
    pub domains: Vec<String>,
    /// The path the proxy's health check requests, for the first of
    /// `domains`; empty checks only that the port takes connections.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub health_path: String,
    /// How long a new container has to pass its health check, in seconds.
    pub health_timeout: u32,
    pub restart: Restart,
    /// The service's private name, [`private_domain`], which this node's
    /// DNS answers with this unit's container.
    pub private_domain: String,
    /// Where the service's volume, [`volume_name`], is mounted in its
    /// container: an absolute path; empty for a service with no volume. A
    /// unit with a volume is never run twice at once: a deploy stops the old
    /// container before it starts the new one.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub volume: String,
    /// The most memory its container may use, in MiB; 0 for no limit.
    pub memory_mib: u32,
    /// The most CPU its container may use, in thousandths of a core; 0 for
    /// no limit.
    pub cpu_millicores: u32,
    /// What the image's registry takes to pull it, for an image from a
    /// private registry; none for a public image or one built here.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub registry_auth: Option<RegistryAuth>,
    /// [`Unit::compute_fingerprint`], which Meridian fills in.
    pub fingerprint: String,
}

/// A registry's username and password, or token, to pull an image with.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RegistryAuth {
    pub username: String,
    /// A secret, never logged.
    pub password: String,
}

impl fmt::Debug for RegistryAuth {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("RegistryAuth")
            .field("username", &self.username)
            .field("password", &"<redacted>")
            .finish()
    }
}

impl fmt::Debug for Unit {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Unit")
            .field("key", &self.key)
            .field("project", &self.project)
            .field("service", &self.service)
            .field("deployment", &self.deployment)
            .field("image", &self.image)
            .field("command", &self.command)
            .field("env", &self.env.keys().collect::<Vec<_>>())
            .field("port", &self.port)
            .field("domains", &self.domains)
            .field("health_path", &self.health_path)
            .field("health_timeout", &self.health_timeout)
            .field("restart", &self.restart)
            .field("private_domain", &self.private_domain)
            .field("volume", &self.volume)
            .field("memory_mib", &self.memory_mib)
            .field("cpu_millicores", &self.cpu_millicores)
            .field("registry_auth", &self.registry_auth)
            .field("fingerprint", &self.fingerprint)
            .finish()
    }
}

/// A unit's restart policy.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct Restart {
    pub policy: RestartPolicy,
    /// How many restarts `on-failure` allows; 0 for no limit. The other
    /// policies ignore it.
    pub max_retries: u32,
}

/// When Docker restarts a unit's container.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum RestartPolicy {
    No,
    OnFailure,
    Always,
}

/// What a node sends to `POST /agent/reports`.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Report {
    pub units: Vec<UnitReport>,
    /// This node's proxy mesh listener, `<ip>:8081` on its container subnet;
    /// empty while it has no proxy.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub proxy: String,
    /// This server's MagicDNS name, as the installer last found it, so a
    /// server renamed on the tailnet, or one that joined before Meridian
    /// knew tailnet names, is reached at its name; empty when it has none.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tailnet_name: String,
    /// Every tunnel connector this node runs, as it looked just before
    /// sending: empty when it runs none, `None` when it couldn't look, and
    /// Meridian keeps what it had.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub connectors: Option<Vec<Connector>>,
}

/// The most [`Report::connectors`] Meridian keeps of one node.
pub const MAX_CONNECTORS: usize = 16;

/// A tunnel connector a node runs: one cloudflared run, as Cloudflare
/// knows it, and the token it runs, so Meridian knows whose each of the
/// tunnel's connectors is and whether it has the tunnel's token now.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Connector {
    /// The connector id cloudflared made as it started, which Cloudflare
    /// lists the connector's connections under as their client id: a UUID,
    /// new each time cloudflared starts.
    pub id: String,
    /// [`token_hash`] of the token it runs.
    pub token_hash: String,
}

/// The SHA-256, in hex, of a tunnel connector's token: what a node reports
/// of it, never the token itself.
pub fn token_hash(token: &str) -> String {
    crate::sha256_hex(token.as_bytes())
}

/// A node's status for one unit.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct UnitReport {
    pub key: String,
    /// The deployment the unit runs; 0 for a unit removed that the node
    /// never knew, such as one whose first apply was cut short.
    pub deployment: i64,
    pub status: UnitStatus,
    /// Why it failed: at most [`MAX_ERROR_BYTES`].
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    /// The address of the container that serves it, on this node's
    /// container subnet; empty while none does.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub address: String,
}

/// Where a unit stands on its node.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum UnitStatus {
    /// The node started deploying it.
    Applying,
    /// Its container is up and serving.
    Succeeded,
    /// It didn't deploy, or didn't come off the node; the node retries.
    Failed,
    /// It is gone from the node.
    Removed,
}

impl UnitStatus {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Applying => "applying",
            Self::Succeeded => "succeeded",
            Self::Failed => "failed",
            Self::Removed => "removed",
        }
    }
}

impl fmt::Display for UnitStatus {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

/// What a new server sends to `POST /agent/join`, with the one-use join
/// token from the line Meridian showed.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JoinRequest {
    /// The join token: a secret, never logged.
    pub token: String,
    pub hostname: String,
    pub machine_id: String,
    /// Its MagicDNS name, where the other servers reach its WireGuard: every
    /// server is on the tailnet.
    pub tailnet_name: String,
    /// The WireGuard public key `meridian-node mesh-key` printed.
    pub wg_public_key: String,
}

impl fmt::Debug for JoinRequest {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("JoinRequest")
            .field("token", &"<redacted>")
            .field("hostname", &self.hostname)
            .field("machine_id", &self.machine_id)
            .field("tailnet_name", &self.tailnet_name)
            .field("wg_public_key", &self.wg_public_key)
            .finish()
    }
}

/// Meridian's answer to a join: the server's id and agent token, and its
/// place on the mesh. The installer keeps the roles it joined with itself.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JoinResult {
    pub server_id: i64,
    /// The server's own agent token: a secret, never logged.
    pub agent_token: String,
    /// Its mesh address, without a prefix: `10.210.0.5`.
    pub mesh_address: String,
    /// A node's container subnet, which its `meridian` network uses; empty
    /// for a server that isn't a node.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subnet: String,
}

impl fmt::Debug for JoinResult {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("JoinResult")
            .field("server_id", &self.server_id)
            .field("agent_token", &"<redacted>")
            .field("mesh_address", &self.mesh_address)
            .field("subnet", &self.subnet)
            .finish()
    }
}
