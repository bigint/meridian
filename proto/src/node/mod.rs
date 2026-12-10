pub mod control;
mod digest;
pub mod network;

use std::collections::BTreeMap;
use std::fmt;
use std::net::IpAddr;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

pub const REPORTS_PATH: &str = "/agent/reports";
/// Who a node token belongs to, for the installer: 401 once its server is deleted.
pub const NODE_PATH: &str = "/agent/node";
/// The old node `PUT`s the volume archive here (or `POST`s `/failed`); the new node `GET`s it.
pub const VOLUMES_PATH: &str = "/agent/volumes";

pub const MAX_REPORT_BYTES: usize = 1 << 20;
pub const MAX_ERROR_BYTES: usize = 4 << 10;

pub const PULL_TIMEOUT: Duration = Duration::from_mins(10);
pub const MAX_HEALTH_TIMEOUT: Duration = Duration::from_mins(10);
/// Pull, health check, then 3 min for switch, drain and stops; Meridian counts a node busy this long.
pub const UNIT_TIMEOUT: Duration =
    Duration::from_secs(PULL_TIMEOUT.as_secs() + MAX_HEALTH_TIMEOUT.as_secs() + 3 * 60);

pub const PROXY_PEER_PORT: u16 = 8081;

/// The builder's registry, plain HTTP on its private address.
pub const REGISTRY_PORT: u16 = 5000;

pub const PRIVATE_ZONE: &str = "meridian.internal";

/// Same in every project: a container only ever resolves its own project's copy.
pub fn private_domain(service: &str) -> String {
    format!("{service}.{PRIVATE_ZONE}")
}

/// Volumes made before volume ids were named after their service, whose id they took.
pub fn volume_name(volume: Uuid) -> String {
    format!("meridian-svc-{volume}")
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Desired {
    pub revision: String,
    pub server: Uuid,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subnet: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tunnel: Option<Tunnel>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub routes: BTreeMap<String, Vec<String>>,
    /// Peers whose forwarding headers we trust: subnet routes don't masquerade, so source IPs survive.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub proxy_peers: Vec<IpAddr>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub region: Option<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
    /// Every server's private address.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub servers: Vec<IpAddr>,
    /// Every other node's containers' subnet.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub subnets: Vec<String>,
    pub units: Vec<Unit>,
    pub remove: Vec<String>,
    /// Volumes, by id, to delete once nothing mounts them.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub drop_volumes: Vec<Uuid>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub exports: Vec<Export>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Export {
    pub service: Uuid,
    pub deployment: Uuid,
    pub upload: bool,
    /// The volume it sends; none from a server before volume ids, which named it after the service.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume: Option<Uuid>,
}

impl Export {
    pub fn volume_id(&self) -> Uuid {
        self.volume.unwrap_or(self.service)
    }
}

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Tunnel {
    pub token: String,
}

impl fmt::Debug for Tunnel {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Tunnel")
            .field("token", &"<redacted>")
            .finish()
    }
}

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Unit {
    pub key: String,
    pub project: Uuid,
    pub service: Uuid,
    pub deployment: Uuid,
    pub image: String,
    /// The start command, run in place of the image's entrypoint and command.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub command: Vec<String>,
    pub env: BTreeMap<String, String>,
    pub port: u16,
    pub domains: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_path: Option<String>,
    /// In seconds.
    pub health_timeout: u32,
    pub restart: Restart,
    pub private_domain: String,
    /// A unit with a volume never runs twice at once: a deploy stops the old container first.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume: Option<String>,
    /// The volume's id; none from a server before volume ids, which named it after the service.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume_id: Option<Uuid>,
    /// Not in the fingerprint, so the unit doesn't redeploy once the move is over.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub volume_from: Option<Uuid>,
    /// 0 means no limit.
    pub memory_mib: u32,
    /// 0 means no limit.
    pub cpu_millicores: u32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub registry_auth: Option<RegistryAuth>,
    pub fingerprint: String,
}

impl Unit {
    /// The id its volume is named after, when it has one.
    pub fn volume_id_or_service(&self) -> Uuid {
        self.volume_id.unwrap_or(self.service)
    }
}

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RegistryAuth {
    pub username: String,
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
            .field("volume_id", &self.volume_id)
            .field("volume_from", &self.volume_from)
            .field("memory_mib", &self.memory_mib)
            .field("cpu_millicores", &self.cpu_millicores)
            .field("registry_auth", &self.registry_auth)
            .field("fingerprint", &self.fingerprint)
            .finish()
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct Restart {
    pub policy: RestartPolicy,
    /// 0 means no limit; only `on-failure` uses it.
    pub max_retries: u32,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum RestartPolicy {
    No,
    OnFailure,
    Always,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Report {
    pub units: Vec<UnitReport>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proxy: Option<String>,
    /// `None` when the node couldn't look; Meridian then keeps what it had.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub connectors: Option<Vec<Connector>>,
    /// What units' volumes hold, measured now and then.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub volumes: Vec<VolumeSize>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct VolumeSize {
    pub key: String,
    pub bytes: u64,
}

pub const MAX_CONNECTORS: usize = 16;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Connector {
    pub id: String,
    pub token_hash: String,
}

pub fn token_hash(token: &str) -> String {
    crate::sha256_hex(token.as_bytes())
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct UnitReport {
    pub key: String,
    /// Nil for a removed unit the node never knew.
    pub deployment: Uuid,
    pub status: UnitStatus,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum UnitStatus {
    Applying,
    Succeeded,
    Failed,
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

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JoinRequest {
    pub token: String,
    pub hostname: String,
    pub machine_id: String,
    pub identity: network::Identity,
}

impl fmt::Debug for JoinRequest {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("JoinRequest")
            .field("token", &"<redacted>")
            .field("hostname", &self.hostname)
            .field("machine_id", &self.machine_id)
            .field("identity", &self.identity)
            .finish()
    }
}

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct JoinResult {
    pub server_id: Uuid,
    pub agent_token: String,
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

/// What `GET` and `PUT` [`NODE_PATH`] answer: who the token belongs to, and where it sits.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Placed {
    pub server: Uuid,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subnet: Option<String>,
}
