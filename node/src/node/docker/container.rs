//! Containers: what the node reads of them, and making, starting,
//! stopping and removing them.

use std::collections::HashMap;
use std::time::Duration;

use bollard::models::{
    ContainerCreateBody, ContainerUpdateBody, EndpointSettings, HealthStatusEnum, HostConfig,
    HostConfigLogConfig, NetworkingConfig, PortBinding, RestartPolicy, RestartPolicyNameEnum,
};
use bollard::query_parameters::{
    CreateContainerOptions, InspectContainerOptions, ListContainersOptions, RemoveContainerOptions,
    RenameContainerOptions, StopContainerOptions,
};

use super::{CALL_TIMEOUT, DockerError, Engine, api, short, status};

/// Where a container is in its life, as Docker says.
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

/// A container's health check result; none without a health check.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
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

/// A container as a listing shows it.
#[derive(Debug, Clone)]
pub struct Summary {
    pub id: String,
    pub name: String,
    pub image_id: String,
    pub state: State,
    pub labels: HashMap<String, String>,
    /// When it was created, in Unix seconds.
    pub created: i64,
}

/// A container as inspecting it shows it.
#[derive(Debug, Clone)]
pub struct Details {
    pub id: String,
    pub image_id: String,
    pub state: State,
    pub health: Option<Health>,
    pub labels: HashMap<String, String>,
    /// `docker run --rm`: the installer's own containers, which meridian-node leaves
    /// alone.
    pub auto_remove: bool,
    /// Its address on each network it is on, by network name.
    pub addresses: HashMap<String, String>,
}

/// When Docker restarts a container.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Restart {
    No,
    Always,
    UnlessStopped,
    /// At most this many times; 0 for no limit.
    OnFailure(u32),
}

/// A container to create.
#[derive(Debug, Clone)]
pub struct Spec {
    pub image: String,
    /// In place of the image's command; empty keeps it.
    pub cmd: Vec<String>,
    /// `KEY=value` entries.
    pub env: Vec<String>,
    pub labels: HashMap<String, String>,
    /// `volume:/path` mounts, as `docker run -v` takes them.
    pub binds: Vec<String>,
    /// TCP ports published on the same port of every host address.
    pub ports: Vec<u16>,
    pub network: String,
    pub restart: Restart,
    /// Capabilities taken from Docker's default set.
    pub cap_drop: Vec<String>,
    /// How long a plain `docker stop`, or Docker shutting down, gives it
    /// before killing it; none keeps Docker's 10 seconds.
    pub stop_timeout: Option<Duration>,
}

impl Engine {
    /// The container named or numbered `name`; none when there is none.
    pub async fn inspect(&self, name: &str) -> Result<Option<Details>, DockerError> {
        let found = self
            .docker
            .inspect_container(name, None::<InspectContainerOptions>)
            .await;
        let found = match found {
            Ok(found) => found,
            Err(err) if status(&err) == Some(404) => return Ok(None),
            Err(err) => return Err(api(format!("inspect {name}"), err)),
        };
        let state = found.state.unwrap_or_default();
        let config = found.config.unwrap_or_default();
        let addresses = found
            .network_settings
            .and_then(|settings| settings.networks)
            .unwrap_or_default()
            .into_iter()
            .filter_map(|(network, endpoint)| {
                endpoint
                    .ip_address
                    .filter(|ip| !ip.is_empty())
                    .map(|ip| (network, ip))
            })
            .collect();
        Ok(Some(Details {
            id: found.id.unwrap_or_default(),
            image_id: found.image.unwrap_or_default(),
            state: state
                .status
                .map_or(State::Unknown, |status| State::parse(status.as_ref())),
            health: state
                .health
                .and_then(|health| health.status)
                .and_then(|status| match status {
                    HealthStatusEnum::STARTING => Some(Health::Starting),
                    HealthStatusEnum::HEALTHY => Some(Health::Healthy),
                    HealthStatusEnum::UNHEALTHY => Some(Health::Unhealthy),
                    _ => None,
                }),
            labels: config.labels.unwrap_or_default(),
            auto_remove: found
                .host_config
                .and_then(|host| host.auto_remove)
                .unwrap_or(false),
            addresses,
        }))
    }

    /// Every container, stopped ones included, that carries all of
    /// `labels`.
    pub async fn list(&self, labels: &[(&str, &str)]) -> Result<Vec<Summary>, DockerError> {
        let filters = HashMap::from([(
            "label".to_owned(),
            labels
                .iter()
                .map(|(key, value)| format!("{key}={value}"))
                .collect(),
        )]);
        let options = ListContainersOptions {
            all: true,
            filters: Some(filters),
            ..Default::default()
        };
        let found = self
            .docker
            .list_containers(Some(options))
            .await
            .map_err(|err| api("list containers", err))?;
        Ok(found
            .into_iter()
            .map(|container| Summary {
                id: container.id.unwrap_or_default(),
                name: container
                    .names
                    .and_then(|names| names.into_iter().next())
                    .map_or_else(String::new, |name| name.trim_start_matches('/').to_owned()),
                image_id: container.image_id.unwrap_or_default(),
                state: container
                    .state
                    .map_or(State::Unknown, |state| State::parse(state.as_ref())),
                labels: container.labels.unwrap_or_default(),
                created: container.created.unwrap_or_default(),
            })
            .collect())
    }

    /// Creates container `name` and returns its id. Every container's logs
    /// are rotated at 10 MB, three files kept: Docker's default keeps them
    /// forever.
    pub async fn create(&self, name: &str, spec: Spec) -> Result<String, DockerError> {
        let port_key = |port: u16| format!("{port}/tcp");
        let port_bindings = spec
            .ports
            .iter()
            .map(|&port| {
                let binding = PortBinding {
                    host_ip: None,
                    host_port: Some(port.to_string()),
                };
                (port_key(port), Some(vec![binding]))
            })
            .collect();
        let restart = match spec.restart {
            Restart::No => (RestartPolicyNameEnum::NO, None),
            Restart::Always => (RestartPolicyNameEnum::ALWAYS, None),
            Restart::UnlessStopped => (RestartPolicyNameEnum::UNLESS_STOPPED, None),
            Restart::OnFailure(0) => (RestartPolicyNameEnum::ON_FAILURE, None),
            Restart::OnFailure(max) => (RestartPolicyNameEnum::ON_FAILURE, Some(i64::from(max))),
        };
        let body = ContainerCreateBody {
            image: Some(spec.image),
            cmd: (!spec.cmd.is_empty()).then_some(spec.cmd),
            env: Some(spec.env),
            labels: Some(spec.labels),
            exposed_ports: Some(spec.ports.iter().map(|&port| port_key(port)).collect()),
            stop_timeout: spec
                .stop_timeout
                .map(|timeout| i64::try_from(timeout.as_secs()).unwrap_or(i64::MAX)),
            host_config: Some(HostConfig {
                binds: Some(spec.binds),
                cap_drop: (!spec.cap_drop.is_empty()).then_some(spec.cap_drop),
                port_bindings: Some(port_bindings),
                restart_policy: Some(RestartPolicy {
                    name: Some(restart.0),
                    maximum_retry_count: restart.1,
                }),
                log_config: Some(HostConfigLogConfig {
                    typ: Some("json-file".to_owned()),
                    config: Some(HashMap::from([
                        ("max-size".to_owned(), "10m".to_owned()),
                        ("max-file".to_owned(), "3".to_owned()),
                    ])),
                }),
                network_mode: Some(spec.network.clone()),
                ..Default::default()
            }),
            networking_config: Some(NetworkingConfig {
                endpoints_config: Some(HashMap::from([(
                    spec.network,
                    EndpointSettings::default(),
                )])),
            }),
            ..Default::default()
        };
        let options = CreateContainerOptions {
            name: Some(name.to_owned()),
            ..Default::default()
        };
        match self.docker.create_container(Some(options), body).await {
            Ok(created) => Ok(created.id),
            Err(err) if status(&err) == Some(409) => Err(DockerError::NameTaken {
                name: name.to_owned(),
            }),
            Err(err) => Err(api(format!("create {name}"), err)),
        }
    }

    /// Starts a container; one already running is fine.
    pub async fn start(&self, id: &str) -> Result<(), DockerError> {
        self.docker
            .start_container(id, None)
            .await
            .map(drop)
            .map_err(|err| api(format!("start {}", short(id)), err))
    }

    /// Stops a container, killing it after `timeout`; one already stopped
    /// is fine.
    pub async fn stop(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        let options = StopContainerOptions {
            t: Some(i32::try_from(timeout.as_secs()).unwrap_or(i32::MAX)),
            ..Default::default()
        };
        // Docker answers once the container has exited, which may take the
        // whole stop timeout: the call gets that on top of its own.
        let after = timeout + CALL_TIMEOUT;
        let stop = self.docker.stop_container(id, Some(options));
        match tokio::time::timeout(after, stop).await {
            Ok(Ok(_)) => Ok(()),
            Ok(Err(err)) => Err(api(format!("stop {}", short(id)), err)),
            Err(_) => Err(DockerError::TimedOut {
                action: format!("stop {}", short(id)),
                after,
            }),
        }
    }

    /// Turns a container's restart policy off, for one that stays on the
    /// host stopped: Docker restarts an `on-failure` container that exited
    /// non-zero when the daemon starts again, which would bring an old
    /// version back beside the new one after a reboot.
    pub async fn no_restart(&self, id: &str) -> Result<(), DockerError> {
        let update = ContainerUpdateBody {
            restart_policy: Some(RestartPolicy {
                name: Some(RestartPolicyNameEnum::NO),
                maximum_retry_count: None,
            }),
            ..Default::default()
        };
        self.docker
            .update_container(id, update)
            .await
            .map_err(|err| api(format!("update {}", short(id)), err))
    }

    /// Stops a container that stays on the host, its restart policy off
    /// first (see [`Engine::no_restart`]).
    pub async fn retire(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        self.no_restart(id).await?;
        self.stop(id, timeout).await
    }

    /// Removes a container by force, keeping its volumes; a missing one is
    /// fine.
    pub async fn remove(&self, id: &str) -> Result<(), DockerError> {
        let options = RemoveContainerOptions {
            force: true,
            ..Default::default()
        };
        match self.docker.remove_container(id, Some(options)).await {
            Ok(()) => Ok(()),
            Err(err) if status(&err) == Some(404) => Ok(()),
            Err(err) => Err(api(format!("remove {}", short(id)), err)),
        }
    }

    pub async fn rename(&self, id: &str, to: &str) -> Result<(), DockerError> {
        let options = RenameContainerOptions {
            name: to.to_owned(),
        };
        self.docker
            .rename_container(id, options)
            .await
            .map_err(|err| api(format!("rename {} to {to}", short(id)), err))
    }
}
