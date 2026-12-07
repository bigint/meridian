use std::collections::HashMap;
use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;

use bollard::container::LogOutput;
use bollard::models::{
    ContainerCreateBody, ContainerUpdateBody, EndpointIpamConfig, EndpointSettings, HealthConfig,
    HealthStatusEnum, HostConfig, HostConfigLogConfig, NetworkingConfig, RestartPolicy,
    RestartPolicyNameEnum,
};
use bollard::query_parameters::{
    CreateContainerOptions, InspectContainerOptions, ListContainersOptions, LogsOptionsBuilder,
    RemoveContainerOptions, RenameContainerOptions, StopContainerOptions,
};
use futures_util::StreamExt as _;

use super::{CALL_TIMEOUT, DockerError, Engine, api, short, status};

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

impl Engine {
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
        let restarts = found.restart_count.unwrap_or_default();
        let state = found.state.unwrap_or_default();
        let config = found.config.unwrap_or_default();
        let host = found.host_config.unwrap_or_default();
        let addresses = addresses(
            found
                .network_settings
                .and_then(|settings| settings.networks),
        );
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
            restarts,
            started_at: state.started_at.unwrap_or_default(),
            finished_at: state.finished_at.unwrap_or_default(),
            labels: config.labels.unwrap_or_default(),
            restart: host
                .restart_policy
                .as_ref()
                .map_or(Restart::No, Restart::parse),
            network_mode: host.network_mode.unwrap_or_default(),
            addresses,
        }))
    }

    pub async fn list(&self, labels: &[(&str, &str)]) -> Result<Vec<Summary>, DockerError> {
        self.list_filtered(
            labels
                .iter()
                .map(|(key, value)| format!("{key}={value}"))
                .collect(),
        )
        .await
    }

    pub async fn list_labelled(&self, key: &str) -> Result<Vec<Summary>, DockerError> {
        self.list_filtered(vec![key.to_owned()]).await
    }

    async fn list_filtered(&self, labels: Vec<String>) -> Result<Vec<Summary>, DockerError> {
        let filters = HashMap::from([("label".to_owned(), labels)]);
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
                addresses: addresses(
                    container
                        .network_settings
                        .and_then(|settings| settings.networks),
                ),
            })
            .collect())
    }

    // Logs rotate at 10 MB, three files: Docker's default keeps them forever.
    pub async fn create(&self, name: &str, spec: Spec) -> Result<String, DockerError> {
        // Only a network of its own gives it an endpoint.
        let endpoint =
            (spec.network != "host" && !spec.network.starts_with("container:")).then(|| {
                HashMap::from([(
                    spec.network.clone(),
                    EndpointSettings {
                        aliases: (!spec.aliases.is_empty()).then_some(spec.aliases),
                        ipam_config: spec.address.map(ipam),
                        ..Default::default()
                    },
                )])
            });
        let body = ContainerCreateBody {
            image: Some(spec.image),
            cmd: (!spec.cmd.is_empty()).then_some(spec.cmd),
            env: Some(spec.env),
            labels: Some(spec.labels),
            healthcheck: (!spec.healthcheck).then(|| HealthConfig {
                test: Some(vec!["NONE".to_owned()]),
                ..Default::default()
            }),
            stop_timeout: spec
                .stop_timeout
                .map(|timeout| i64::try_from(timeout.as_secs()).unwrap_or(i64::MAX)),
            host_config: Some(HostConfig {
                binds: Some(spec.binds),
                cap_drop: (!spec.cap_drop.is_empty()).then_some(spec.cap_drop),
                restart_policy: Some(spec.restart.policy()),
                log_config: Some(HostConfigLogConfig {
                    typ: Some("json-file".to_owned()),
                    config: Some(HashMap::from([
                        ("max-size".to_owned(), "10m".to_owned()),
                        ("max-file".to_owned(), "3".to_owned()),
                    ])),
                }),
                network_mode: Some(spec.network),
                dns: (!spec.dns.is_empty())
                    .then(|| spec.dns.iter().map(ToString::to_string).collect()),
                memory: spec.limits.memory,
                memory_swap: spec.limits.memory,
                nano_cpus: spec.limits.nano_cpus,
                pids_limit: spec.limits.pids,
                ..Default::default()
            }),
            networking_config: endpoint.map(|endpoints| NetworkingConfig {
                endpoints_config: Some(endpoints),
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

    pub async fn start(&self, id: &str) -> Result<(), DockerError> {
        self.docker
            .start_container(id, None)
            .await
            .map(drop)
            .map_err(|err| api(format!("start {}", short(id)), err))
    }

    pub async fn stop(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        let options = StopContainerOptions {
            t: Some(i32::try_from(timeout.as_secs()).unwrap_or(i32::MAX)),
            ..Default::default()
        };
        // Docker answers once the container exits, which may take the whole stop timeout.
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

    // Docker restarts an exited `on-failure` container on daemon start, bringing an old version back.
    pub async fn no_restart(&self, id: &str) -> Result<(), DockerError> {
        self.set_restart(id, Restart::No).await
    }

    pub async fn set_restart(&self, id: &str, restart: Restart) -> Result<(), DockerError> {
        let update = ContainerUpdateBody {
            restart_policy: Some(restart.policy()),
            ..Default::default()
        };
        self.docker
            .update_container(id, update)
            .await
            .map_err(|err| api(format!("update {}", short(id)), err))
    }

    pub async fn retire(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        self.no_restart(id).await?;
        self.stop(id, timeout).await
    }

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

    pub async fn last_logged(
        &self,
        id: &str,
        since: i64,
        tail: Option<u32>,
        needle: &str,
    ) -> Result<Option<String>, DockerError> {
        let tail = tail.map_or_else(|| "all".to_owned(), |tail| tail.to_string());
        let options = LogsOptionsBuilder::new()
            .stdout(true)
            .stderr(true)
            .since(i32::try_from(since).unwrap_or(0))
            .tail(&tail)
            .build();
        let mut found = None;
        let mut search = |line: &[u8]| {
            if let Some((_, rest)) = String::from_utf8_lossy(line).split_once(needle) {
                found = Some(rest.trim_end().to_owned());
            }
        };
        // A line may span Docker's frames: each stream keeps its partial last line.
        let (mut out, mut err) = (Vec::new(), Vec::new());
        let mut chunks = self.docker.logs(id, Some(options));
        while let Some(chunk) = chunks.next().await {
            let (stream, message) =
                match chunk.map_err(|e| api(format!("logs {}", short(id)), e))? {
                    LogOutput::StdErr { message } => (&mut err, message),
                    LogOutput::StdOut { message }
                    | LogOutput::StdIn { message }
                    | LogOutput::Console { message } => (&mut out, message),
                };
            stream.extend_from_slice(&message);
            if let Some(end) = stream.iter().rposition(|&byte| byte == b'\n') {
                let partial = stream.split_off(end + 1);
                stream.split(|&byte| byte == b'\n').for_each(&mut search);
                *stream = partial;
            }
        }
        search(&out);
        search(&err);
        Ok(found)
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

pub(super) fn ipam(address: Ipv4Addr) -> EndpointIpamConfig {
    EndpointIpamConfig {
        ipv4_address: Some(address.to_string()),
        ..Default::default()
    }
}

fn addresses(networks: Option<HashMap<String, EndpointSettings>>) -> HashMap<String, String> {
    networks
        .unwrap_or_default()
        .into_iter()
        .filter_map(|(network, endpoint)| {
            endpoint
                .ip_address
                .filter(|ip| !ip.is_empty())
                .map(|ip| (network, ip))
        })
        .collect()
}
