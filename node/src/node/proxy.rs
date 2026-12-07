// The proxy joins a holder container's network, so an upgrade runs old and new side by side at one address.

use std::collections::{HashMap, HashSet};
use std::net::Ipv4Addr;
use std::time::Duration;

use meridian_proto::container::{PROXY_LABEL, PROXY_NAME};
use meridian_proto::duration::format_duration;
use meridian_proto::proxy::client::{ControlClient, ControlError};
use meridian_proto::proxy::{
    DRAIN_TIMEOUT as DRAIN, DeployRequest, INSTANCE_ENV, Mesh, STOP_TIMEOUT as PROXY_STOP_TIMEOUT,
    Service,
};
use meridian_proto::runtime::report;
use meridian_proto::sha256_hex;
use reqwest::StatusCode;
use tokio_util::sync::CancellationToken;

use super::docker::{Details, DockerError, Engine, Limits, Restart, Spec, State, last_host};
use super::state::Offline;
use crate::docker::short;

pub const NETWORK: &str = "meridian";
pub const HOLDER_NAME: &str = "meridian-proxy-net";
const HOLDER_LABEL: &str = "meridian.proxy.holder";
const HOLDER_STOP_TIMEOUT: Duration = Duration::from_secs(5);
const NEXT_NAME: &str = "meridian-proxy-next";
const OLD_NAME: &str = "meridian-proxy-old";
pub const STOP_TIMEOUT: Duration = Duration::from_secs(30);
const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(500);
// A control socket that accepts but never answers mustn't hold up the pass.
const CONTROL_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum ProxyError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error("{PROXY_NAME} {call}")]
    Control {
        call: &'static str,
        #[source]
        source: ControlError,
    },
    #[error("{PROXY_NAME} {call}: no answer within {}", format_duration(*after))]
    TimedOut { call: &'static str, after: Duration },
    #[error("{PROXY_NAME} not ready after {}", format_duration(READY_TIMEOUT))]
    NotReady(#[source] Box<ProxyError>),
    #[error("the old proxy still holds the control socket")]
    NotYet,
    #[error("{0} is gone")]
    Gone(&'static str),
    #[error("interrupted")]
    Cancelled,
}

#[derive(Debug)]
pub struct Switch<'a> {
    pub service: &'a str,
    // `<container>:<port>`.
    pub target: &'a str,
    pub hosts: &'a [String],
    // None checks only that the target accepts connections.
    pub health_path: Option<&'a str>,
    pub health_timeout: Duration,
}

// It may still have switched: ask `Proxy::target`.
#[derive(Debug, thiserror::Error)]
pub enum SwitchError {
    #[error("{PROXY_NAME} deploy {service}")]
    Control {
        service: String,
        #[source]
        source: ControlError,
    },
    #[error("{PROXY_NAME} deploy {service}: no answer within {}", format_duration(*bound))]
    TimedOut { service: String, bound: Duration },
    #[error("{PROXY_NAME} deploy {service}: interrupted")]
    Cancelled { service: String },
}

const CALL_SLACK: Duration = Duration::from_secs(60);
// The proxy gives up this much sooner, so it never switches to a container we're about to discard.
const WAIT_MARGIN: Duration = Duration::from_secs(15);

#[derive(Debug)]
pub struct Upgrade {
    old: String,
    pub beside: bool,
}

#[derive(Debug)]
pub struct Proxy<'a> {
    pub engine: &'a Engine,
    pub image: &'a str,
    pub control: &'a ControlClient,
    pub offline: Option<&'a Offline>,
    pub address: Option<Ipv4Addr>,
}

// The subnet's last host: the same each time the holder is made, so other nodes keep routing to and trusting it.
pub fn address(subnet: &str) -> Option<Ipv4Addr> {
    last_host(subnet)
}

impl Proxy<'_> {
    pub async fn ensure(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        self.recover().await?;
        let proxy = self.engine.inspect(PROXY_NAME).await?;
        if let Some(proxy) = &proxy
            && proxy.state == State::Running
            && !joined(proxy)
        {
            return self.wait_ready(None, shutdown).await;
        }
        let holder = self.holder(shutdown).await?;
        if let Some(proxy) = proxy {
            if joins(&proxy, &holder) {
                if proxy.state != State::Running {
                    self.engine.start(&proxy.id).await?;
                    tracing::info!("started {PROXY_NAME}");
                }
                return self.wait_ready(None, shutdown).await;
            }
            // Its network is gone: made again in the holder's.
            self.engine.remove(&proxy.id).await?;
        }
        self.engine.pull(self.image, None, shutdown).await?;
        self.create(PROXY_NAME, self.image, &holder.id, shutdown)
            .await
    }

    async fn recover(&self) -> Result<(), ProxyError> {
        if let Some(next) = self.engine.inspect(NEXT_NAME).await? {
            if self.engine.inspect(PROXY_NAME).await?.is_some() {
                self.engine.remove(&next.id).await?;
            } else {
                self.engine.rename(&next.id, PROXY_NAME).await?;
            }
        }
        if let Some(old) = self.engine.inspect(OLD_NAME).await? {
            self.engine.remove(&old.id).await?;
        }
        Ok(())
    }

    async fn holder(&self, shutdown: &CancellationToken) -> Result<Details, ProxyError> {
        let spec = Self::holder_spec(self.image, self.address);
        if let Some(holder) = self.engine.inspect(HOLDER_NAME).await? {
            if holder.labels.get(HOLDER_LABEL) == spec.labels.get(HOLDER_LABEL) {
                if holder.state == State::Running {
                    return Ok(holder);
                }
                self.engine.start(&holder.id).await?;
                return self.inspect_holder().await;
            }
            tracing::info!("making {HOLDER_NAME} again, at {:?}", self.address);
            self.engine.remove(&holder.id).await?;
        }
        self.engine.pull(self.image, None, shutdown).await?;
        let id = self.engine.create(HOLDER_NAME, spec).await?;
        self.engine.start(&id).await?;
        tracing::info!("started {HOLDER_NAME}");
        self.inspect_holder().await
    }

    async fn inspect_holder(&self) -> Result<Details, ProxyError> {
        self.engine
            .inspect(HOLDER_NAME)
            .await?
            .ok_or_else(|| ProxyError::Gone(HOLDER_NAME))
    }

    // The image is pulled first, so a failed pull changes nothing.
    pub async fn outdated(
        &self,
        shutdown: &CancellationToken,
    ) -> Result<Option<Upgrade>, ProxyError> {
        let Some(proxy) = self.engine.inspect(PROXY_NAME).await? else {
            return Ok(None);
        };
        self.engine.pull(self.image, None, shutdown).await?;
        let want = Self::holder_spec(self.image, self.address);
        let in_holder = self
            .engine
            .inspect(HOLDER_NAME)
            .await?
            .is_some_and(|holder| {
                holder.state == State::Running
                    && holder.labels.get(HOLDER_LABEL) == want.labels.get(HOLDER_LABEL)
                    && joins(&proxy, &holder)
            });
        if in_holder
            && proxy.image_id == self.engine.image_id(self.image).await?
            && proxy.labels.get(PROXY_LABEL).map(String::as_str) == Some(made().as_str())
        {
            return Ok(None);
        }
        Ok(Some(Upgrade {
            old: proxy.image_id,
            beside: in_holder && proxy.state == State::Running,
        }))
    }

    // Call with no deploy running and tunnel connectors stopped: until a proxy answers they'd fail requests.
    pub async fn upgrade(
        &self,
        upgrade: &Upgrade,
        shutdown: &CancellationToken,
    ) -> Result<(), ProxyError> {
        tracing::info!("replacing {PROXY_NAME} with {}", self.image);
        let old = upgrade.old.as_str();
        if upgrade.beside {
            self.take_over(shutdown).await?;
        } else if let Err(err) = self.replace(self.image, shutdown).await {
            // Shutting down: the new one may yet answer, and the next start looks again.
            if !matches!(err, ProxyError::Cancelled) {
                match self.replace(old, shutdown).await {
                    Ok(()) => tracing::info!("{PROXY_NAME} runs its previous image again"),
                    Err(back) => {
                        tracing::warn!(
                            "{PROXY_NAME} back on its previous image: {}",
                            report(&back)
                        );
                    }
                }
            }
            return Err(err);
        }
        // Kept while the new proxy or the holder runs it too.
        if let Err(err) = self.engine.remove_image(old).await {
            tracing::debug!("{}", report(&err));
        }
        Ok(())
    }

    async fn take_over(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        let holder = self.inspect_holder().await?;
        let old = self
            .engine
            .inspect(PROXY_NAME)
            .await?
            .ok_or(ProxyError::Gone(PROXY_NAME))?;
        if let Some(next) = self.engine.inspect(NEXT_NAME).await? {
            self.engine.remove(&next.id).await?;
        }
        if let Err(err) = self
            .create(NEXT_NAME, self.image, &holder.id, shutdown)
            .await
        {
            if let Err(gone) = self.engine.remove(NEXT_NAME).await {
                tracing::warn!("{}", report(&gone));
            }
            return Err(err);
        }
        self.engine.rename(&old.id, OLD_NAME).await?;
        self.engine.rename(NEXT_NAME, PROXY_NAME).await?;
        tracing::info!("the new {PROXY_NAME} took over: stopping the old one");
        self.engine.stop(&old.id, PROXY_STOP_TIMEOUT).await?;
        self.engine.remove(&old.id).await?;
        Ok(())
    }

    async fn replace(&self, image: &str, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        if let Some(proxy) = self.engine.inspect(PROXY_NAME).await? {
            if proxy.state == State::Running {
                self.engine.stop(&proxy.id, PROXY_STOP_TIMEOUT).await?;
            }
            self.engine.remove(&proxy.id).await?;
        }
        let holder = self.holder(shutdown).await?;
        self.create(PROXY_NAME, image, &holder.id, shutdown).await
    }

    async fn create(
        &self,
        name: &str,
        image: &str,
        holder: &str,
        shutdown: &CancellationToken,
    ) -> Result<(), ProxyError> {
        let instance = format!("{:032x}", rand::random::<u128>());
        let id = self
            .engine
            .create(name, Self::spec(image, holder, &instance))
            .await?;
        self.engine.start(&id).await?;
        tracing::info!("started {name} ({image})");
        self.wait_ready(Some(&instance), shutdown).await?;
        if let Some(offline) = self.offline {
            self.set_mesh(&offline.mesh()).await?;
        }
        Ok(())
    }

    // No published ports: only the tunnel and other nodes over the tailnet reach it, so nothing bypasses Cloudflare.
    fn spec(image: &str, holder: &str, instance: &str) -> Spec {
        Spec {
            image: image.to_owned(),
            cmd: Vec::new(),
            env: vec![format!("{INSTANCE_ENV}={instance}")],
            labels: HashMap::from([(PROXY_LABEL.to_owned(), made())]),
            binds: PROXY_BINDS.map(str::to_owned).to_vec(),
            network: format!("container:{holder}"),
            address: None,
            aliases: Vec::new(),
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
            stop_timeout: Some(PROXY_STOP_TIMEOUT),
            limits: Limits::default(),
            healthcheck: true,
        }
    }

    // The image is not in the hash: the holder never needs another.
    fn holder_spec(image: &str, address: Option<Ipv4Addr>) -> Spec {
        let spec = Spec {
            image: image.to_owned(),
            cmd: vec!["hold".to_owned()],
            env: Vec::new(),
            labels: HashMap::new(),
            binds: Vec::new(),
            network: NETWORK.to_owned(),
            address,
            aliases: vec![PROXY_NAME.to_owned()],
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
            stop_timeout: Some(HOLDER_STOP_TIMEOUT),
            limits: Limits::default(),
            // The image's health check is the proxy's, which the holder doesn't run.
            healthcheck: false,
        };
        let made = format!(
            "{:?}",
            (
                &spec.cmd,
                &spec.network,
                spec.address,
                &spec.aliases,
                spec.restart
            )
        );
        let mut hash = sha256_hex(made.as_bytes());
        hash.truncate(32);
        Spec {
            labels: HashMap::from([(HOLDER_LABEL.to_owned(), hash)]),
            ..spec
        }
    }

    pub async fn listener(&self) -> Result<Option<String>, DockerError> {
        let Some(proxy) = self.engine.inspect(PROXY_NAME).await? else {
            return Ok(None);
        };
        if proxy.state != State::Running {
            return Ok(None);
        }
        let on_network = if joined(&proxy) {
            self.engine.inspect(HOLDER_NAME).await?
        } else {
            Some(proxy)
        };
        Ok(on_network.and_then(|container| container.addresses.get(NETWORK).cloned()))
    }

    // Matching `instance` keeps the old proxy from passing for the new one.
    async fn wait_ready(
        &self,
        instance: Option<&str>,
        shutdown: &CancellationToken,
    ) -> Result<(), ProxyError> {
        let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
        loop {
            let left = deadline.saturating_duration_since(tokio::time::Instant::now());
            let last = match instance {
                None => match tokio::time::timeout(left, self.control.list()).await {
                    Ok(Ok(_)) => return Ok(()),
                    Ok(Err(source)) => ProxyError::Control {
                        call: "list",
                        source,
                    },
                    Err(_) => ProxyError::TimedOut {
                        call: "list",
                        after: left,
                    },
                },
                Some(want) => match tokio::time::timeout(left, self.control.instance()).await {
                    Ok(Ok(have)) if have == want => return Ok(()),
                    Ok(Ok(_)) => ProxyError::NotYet,
                    Ok(Err(source)) => ProxyError::Control {
                        call: "instance",
                        source,
                    },
                    Err(_) => ProxyError::TimedOut {
                        call: "instance",
                        after: left,
                    },
                },
            };
            if tokio::time::Instant::now() + READY_INTERVAL > deadline {
                return Err(ProxyError::NotReady(Box::new(last)));
            }
            shutdown
                .run_until_cancelled(tokio::time::sleep(READY_INTERVAL))
                .await
                .ok_or(ProxyError::Cancelled)?;
        }
    }

    pub async fn deploy(
        &self,
        switch: &Switch<'_>,
        shutdown: &CancellationToken,
    ) -> Result<(), SwitchError> {
        let bound = switch.health_timeout + DRAIN + CALL_SLACK;
        let request = DeployRequest {
            target: switch.target.to_owned(),
            hosts: switch.hosts.to_vec(),
            health_path: switch.health_path.map(str::to_owned),
            health_timeout_ms: Some(millis(switch.health_timeout)),
            wait_ms: Some(millis(bound.saturating_sub(DRAIN + WAIT_MARGIN))),
        };
        let service = || switch.service.to_owned();
        let call = tokio::time::timeout(bound, self.control.deploy(switch.service, &request));
        match shutdown.run_until_cancelled(call).await {
            None => Err(SwitchError::Cancelled { service: service() }),
            Some(Err(_)) => Err(SwitchError::TimedOut {
                service: service(),
                bound,
            }),
            Some(Ok(Err(source))) => Err(SwitchError::Control {
                service: service(),
                source,
            }),
            Some(Ok(Ok(()))) => Ok(()),
        }
    }

    // Not cancellable: it runs after a deploy was interrupted.
    pub async fn target(&self, service: &str) -> Result<Option<String>, ProxyError> {
        let services: Vec<Service> = self
            .control("list", CONTROL_TIMEOUT, self.control.list())
            .await?;
        Ok(services
            .into_iter()
            .find(|s| s.name == service)
            .map(|s| s.target))
    }

    pub async fn remove(&self, service: &str) -> Result<(), ProxyError> {
        let answer = self.control.remove(service);
        match self
            .control("remove", CONTROL_TIMEOUT + DRAIN, answer)
            .await
        {
            Err(ProxyError::Control {
                source: ControlError::Server { status, .. },
                ..
            }) if status == StatusCode::NOT_FOUND => Ok(()),
            result => result,
        }
    }

    pub async fn unroute(&self, ids: &[&str]) -> Result<(), ProxyError> {
        let hosts: HashSet<&str> = ids.iter().map(|id| short(id)).collect();
        let services: Vec<Service> = self
            .control("list", CONTROL_TIMEOUT, self.control.list())
            .await?;
        for service in services {
            let host = service
                .target
                .rsplit_once(':')
                .map_or(service.target.as_str(), |(host, _)| host);
            if hosts.contains(host) {
                self.remove(&service.name).await?;
            }
        }
        Ok(())
    }

    pub async fn set_mesh(&self, mesh: &Mesh) -> Result<(), ProxyError> {
        self.control("mesh", CONTROL_TIMEOUT, self.control.set_mesh(mesh))
            .await
    }

    async fn control<T>(
        &self,
        call: &'static str,
        after: Duration,
        answer: impl Future<Output = Result<T, ControlError>>,
    ) -> Result<T, ProxyError> {
        tokio::time::timeout(after, answer)
            .await
            .map_err(|_| ProxyError::TimedOut { call, after })?
            .map_err(|source| ProxyError::Control { call, source })
    }
}

fn millis(duration: Duration) -> u64 {
    u64::try_from(duration.as_millis()).unwrap_or(u64::MAX)
}

const PROXY_BINDS: [&str; 2] = [
    "meridian_proxy_state:/var/lib/meridian-proxy",
    "meridian_proxy_run:/run/meridian-proxy",
];

fn made() -> String {
    let made = format!(
        "{:?}",
        (
            PROXY_BINDS,
            "holder",
            Restart::UnlessStopped,
            PROXY_STOP_TIMEOUT
        )
    );
    let mut hash = sha256_hex(made.as_bytes());
    hash.truncate(32);
    hash
}

fn joined(proxy: &Details) -> bool {
    proxy.network_mode.starts_with("container:")
}

fn joins(proxy: &Details, holder: &Details) -> bool {
    proxy.network_mode == format!("container:{}", holder.id)
        && (proxy.state != State::Running || proxy.started() >= holder.started())
}
