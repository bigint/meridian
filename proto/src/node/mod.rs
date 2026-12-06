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
use uuid::Uuid;

use serde::{Deserialize, Serialize};

/// Where a node pulls its desired state.
pub const DESIRED_PATH: &str = "/agent/desired";
/// Where a node sends its unit reports.
pub const REPORTS_PATH: &str = "/agent/reports";
/// Where a volume moving between nodes passes through Meridian:
/// `/agent/volumes/<deployment>`. The node it leaves `PUT`s its archive
/// there, or `POST`s `/failed` with why it couldn't; the node it moves to
/// `GET`s it.
pub const VOLUMES_PATH: &str = "/agent/volumes";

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

/// The proxy's peer listener: other nodes' proxies send the requests for
/// this node's services here, over the tailnet, and it serves only this
/// node's own.
pub const PROXY_PEER_PORT: u16 = 8081;

/// Where a builder's registry is served on the tailnet: Tailscale Serve
/// terminates TLS there with the builder's own ts.net certificate and hands
/// the requests to the registry on the builder's loopback.
pub const REGISTRY_PORT: u16 = 5000;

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
pub fn volume_name(service: Uuid) -> String {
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
    pub server: Uuid,
    /// This node's container subnet, `10.211.3.0/24`, which it advertises
    /// to the tailnet as a subnet route; empty on a server that runs no
    /// units.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subnet: Option<String>,
    /// The tunnel connector this server runs; none on a server that serves
    /// no traffic.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tunnel: Option<Tunnel>,
    /// Where each domain served on another node goes: that node's proxy, at
    /// its peer listener. A request for one can reach this node through the
    /// shared tunnel.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub routes: BTreeMap<String, Vec<String>>,
    /// The addresses other nodes' proxies forward from: each other live
    /// node's proxy's own, which containers keep across the tailnet (subnet
    /// routes don't masquerade), and a control server's tailnet address,
    /// which its proxy's traffic from Meridian's own network leaves with.
    /// This node's proxy believes forwarding headers on its peer listener
    /// only from these.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub proxy_peers: Vec<IpAddr>,
    /// This node's region, its proxy's hop in each request's
    /// `X-Meridian-Trace`: the server's `region` label, else its name.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub region: Option<String>,
    /// Where each service has a copy running on another node, by project,
    /// then by service name, the first label of its private name,
    /// [`private_domain`]: its containers' addresses there, on those nodes'
    /// container subnets, which every container reaches over the tailnet. The
    /// node's own copy, when it runs one, goes first in its answers; these
    /// are for the rest, and for a service that runs on one node only.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
    pub units: Vec<Unit>,
    /// Keys of units this server should remove.
    pub remove: Vec<String>,
    /// Services that were deleted: this server deletes each one's volume,
    /// [`volume_name`], with the data in it, once no container uses it.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub drop_volumes: Vec<Uuid>,
    /// Services with a volume moving off this server: it stops each one's
    /// containers and keeps them stopped, and sends its volume's data to
    /// Meridian when asked. Once one is no longer listed, the move failed
    /// and it runs here again, or it went live elsewhere and its unit is
    /// removed.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub exports: Vec<Export>,
}

/// A service with a volume moving off a node, see [`Desired::exports`].
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Export {
    pub service: Uuid,
    /// The deployment that moves it.
    pub deployment: Uuid,
    /// Whether Meridian still wants the volume's data: the node `PUT`s it
    /// to [`VOLUMES_PATH`]`/<deployment>`.
    pub upload: bool,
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

/// A service's copy on one node, resolved by Meridian: everything
/// `meridian-node` needs to run it. A service runs a copy on every node it
/// may use, or, with a volume or when it asks to, on one node.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Unit {
    /// `svc-<service>-0`.
    pub key: String,
    pub project: Uuid,
    pub service: Uuid,
    pub deployment: Uuid,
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
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_path: Option<String>,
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
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume: Option<String>,
    /// The deployment that moves the service here from another node: before
    /// the unit first runs here for it, its volume is made afresh from the
    /// data the old node sent, at [`VOLUMES_PATH`]`/<deployment>`. Not part
    /// of the fingerprint, so the unit doesn't deploy again once the move is
    /// over.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume_from: Option<Uuid>,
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
            .field("volume_from", &self.volume_from)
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
    /// This node's proxy peer listener, `<ip>:8081` on its container subnet;
    /// empty while it has no proxy.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proxy: Option<String>,
    /// This server's MagicDNS name, as the installer last found it, so a
    /// server renamed on the tailnet, or one that joined before Meridian
    /// knew tailnet names, is reached at its name; empty when it has none.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tailnet_name: Option<String>,
    /// This server's tailnet IPv4 address, as Tailscale last gave it: what
    /// its containers' traffic to other servers leaves with when it isn't a
    /// node's. Empty when meridian-node couldn't ask Tailscale.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tailnet_ip: Option<String>,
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
    pub deployment: Uuid,
    pub status: UnitStatus,
    /// Why it failed: at most [`MAX_ERROR_BYTES`].
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    /// The address of the container that serves it, on this node's
    /// container subnet; empty while none does.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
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

impl TryFrom<String> for UnitStatus {
    type Error = crate::UnknownWord;

    fn try_from(word: String) -> Result<Self, Self::Error> {
        [Self::Applying, Self::Succeeded, Self::Failed, Self::Removed]
            .into_iter()
            .find(|status| status.as_str() == word)
            .ok_or(crate::UnknownWord {
                kind: "unit status",
                word,
            })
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
    /// Its MagicDNS name, where the other servers reach it: every server is
    /// on the tailnet.
    pub tailnet_name: String,
    /// Its Tailscale stable node ID, `.Self.ID` in `tailscale status`: what
    /// a server joining again proves it is the same machine with.
    pub tailscale_id: String,
}

impl fmt::Debug for JoinRequest {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("JoinRequest")
            .field("token", &"<redacted>")
            .field("hostname", &self.hostname)
            .field("machine_id", &self.machine_id)
            .field("tailnet_name", &self.tailnet_name)
            .field("tailscale_id", &self.tailscale_id)
            .finish()
    }
}

/// Meridian's answer to a join: the server's id and agent token, and a
/// node's container subnet. The installer keeps the roles it joined with itself.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JoinResult {
    pub server_id: Uuid,
    /// The server's own agent token: a secret, never logged.
    pub agent_token: String,
    /// A node's container subnet, which its `meridian` network uses; empty
    /// for a server that isn't a node.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subnet: Option<String>,
}

impl fmt::Debug for JoinResult {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("JoinResult")
            .field("server_id", &self.server_id)
            .field("agent_token", &"<redacted>")
            .field("subnet", &self.subnet)
            .finish()
    }
}
