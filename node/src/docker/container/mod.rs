mod create;
mod inspect;
mod run;
mod swap;

pub use self::swap::Swap;

use std::collections::HashMap;
use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;

use bollard::models::{RestartPolicy, RestartPolicyNameEnum};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum State {
    Created,
    Running,
    Paused,
    Restarting,
    Removing,
    Exited,
    Dead,
    Unknown,
}

impl State {
    fn parse(state: &str) -> Self {
        match state {
            "created" => Self::Created,
            "running" => Self::Running,
            "paused" => Self::Paused,
            "restarting" => Self::Restarting,
            "removing" => Self::Removing,
            "exited" => Self::Exited,
            "dead" => Self::Dead,
            _ => Self::Unknown,
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            Self::Created => "created",
            Self::Running => "running",
            Self::Paused => "paused",
            Self::Restarting => "restarting",
            Self::Removing => "removing",
            Self::Exited => "exited",
            Self::Dead => "dead",
            Self::Unknown => "unknown",
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub enum Health {
    Starting,
    Healthy,
    Unhealthy,
}

impl Health {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Starting => "starting",
            Self::Healthy => "healthy",
            Self::Unhealthy => "unhealthy",
        }
    }
}

#[derive(Debug, Clone)]
pub struct Summary {
    pub id: String,
    pub name: String,
    pub image_id: String,
    pub state: State,
    pub labels: HashMap<String, String>,
    pub created: i64,
    pub addresses: HashMap<String, String>,
}

#[derive(Debug)]
pub struct Details {
    pub id: String,
    pub name: String,
    /// As the container was made from, not its id.
    pub image: String,
    pub image_id: String,
    pub state: State,
    pub health: Option<Health>,
    pub restarts: i64,
    pub started_at: String,
    pub finished_at: String,
    pub labels: HashMap<String, String>,
    pub restart: Restart,
    pub network_mode: String,
    pub addresses: HashMap<String, String>,
}

impl Details {
    pub fn started(&self) -> Option<time::OffsetDateTime> {
        time::OffsetDateTime::parse(
            &self.started_at,
            &time::format_description::well_known::Rfc3339,
        )
        .ok()
    }
}

#[derive(Debug, Clone, Copy)]
pub enum Restart {
    No,
    Always,
    UnlessStopped,
    // 0 for no limit.
    OnFailure(u32),
}

impl Restart {
    fn policy(self) -> RestartPolicy {
        let (name, max) = match self {
            Self::No => (RestartPolicyNameEnum::NO, None),
            Self::Always => (RestartPolicyNameEnum::ALWAYS, None),
            Self::UnlessStopped => (RestartPolicyNameEnum::UNLESS_STOPPED, None),
            Self::OnFailure(0) => (RestartPolicyNameEnum::ON_FAILURE, None),
            Self::OnFailure(max) => (RestartPolicyNameEnum::ON_FAILURE, Some(i64::from(max))),
        };
        RestartPolicy {
            name: Some(name),
            maximum_retry_count: max,
        }
    }

    fn parse(policy: &RestartPolicy) -> Self {
        match policy.name {
            Some(RestartPolicyNameEnum::ALWAYS) => Self::Always,
            Some(RestartPolicyNameEnum::UNLESS_STOPPED) => Self::UnlessStopped,
            Some(RestartPolicyNameEnum::ON_FAILURE) => Self::OnFailure(
                policy
                    .maximum_retry_count
                    .and_then(|max| u32::try_from(max).ok())
                    .unwrap_or(0),
            ),
            _ => Self::No,
        }
    }
}

#[derive(Debug)]
pub struct Spec {
    pub image: String,
    /// Replaces the image's own when set.
    pub entrypoint: Vec<String>,
    pub cmd: Vec<String>,
    pub env: Vec<String>,
    pub labels: HashMap<String, String>,
    pub binds: Vec<String>,
    pub network: String,
    // Only a network made on a subnet of our own takes one.
    pub address: Option<Ipv4Addr>,
    pub aliases: Vec<String>,
    pub dns: Vec<IpAddr>,
    pub restart: Restart,
    pub cap_drop: Vec<String>,
    /// Kernel settings of its own network namespace.
    pub sysctls: HashMap<String, String>,
    pub stop_timeout: Option<Duration>,
    pub limits: Limits,
    pub healthcheck: bool,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Limits {
    // Swap is held to it too, so a container at its limit is killed rather than swapping.
    pub memory: Option<i64>,
    pub nano_cpus: Option<i64>,
    pub pids: Option<i64>,
}
