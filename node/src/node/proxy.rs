//! The proxy on this host: its container, which meridian-node makes, starts and
//! upgrades, and its control socket, which meridian-node calls to route
//! services. The socket's directory is a volume meridian-node and the proxy
//! both mount.
//!
//! The proxy joins the network of another container, the holder, which
//! only waits: it holds the proxy's address on [`NETWORK`] and the proxy's
//! name as its alias there, which the tunnel connector reaches it at. An
//! upgrade starts the new proxy beside the old one in that network, where
//! both listen on the same ports, and stops the old one only once the new
//! one answers: the site never goes without a proxy, on a node alone in
//! its region too.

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

/// The bridge the proxy and every unit's container join. On a node it is
/// made on the node's container subnet, which the tailnet routes to it.
pub const NETWORK: &str = "meridian";
/// The container that holds the proxy's network: on [`NETWORK`] at
/// [`Proxy::address`], with [`PROXY_NAME`] as its alias there. Every proxy
/// meridian-node makes joins it.
pub const HOLDER_NAME: &str = "meridian-proxy-net";
/// Holds a hash of how meridian-node made the holder, its address
/// included, so a holder made otherwise is made again.
const HOLDER_LABEL: &str = "meridian.proxy.holder";
/// How long the holder has to stop: it only waits.
const HOLDER_STOP_TIMEOUT: Duration = Duration::from_secs(5);
/// The name a new proxy starts under, beside the old one, until it takes
/// over.
const NEXT_NAME: &str = "meridian-proxy-next";
/// The name the old proxy stops under once the new one took over.
const OLD_NAME: &str = "meridian-proxy-old";
/// How long a container has to stop before Docker kills it.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(30);
/// How long a fresh proxy has to answer on its control socket.
const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(500);
/// How long a list or mesh call may take: a proxy whose control
/// socket accepts but never answers mustn't hold up the pass.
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

/// What a deploy asks the proxy to do.
#[derive(Debug)]
pub struct Switch<'a> {
    pub service: &'a str,
    /// `<container>:<port>`.
    pub target: &'a str,
    pub hosts: &'a [String],
    /// The path the health check requests, for the first of `hosts`; none
    /// checks only that the target takes connections.
    pub health_path: Option<&'a str>,
    pub health_timeout: Duration,
}

/// A deploy failed. It may still have switched: ask [`Proxy::target`].
#[derive(Debug, thiserror::Error)]
pub enum SwitchError {
    /// The call broke off, or the proxy said no; with a wait that can still
    /// be after the swap, while the old target drains.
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

/// Added to a deploy's health timeout and drain to bound the call.
const CALL_SLACK: Duration = Duration::from_secs(60);
/// How much sooner than meridian-node's bound, less the drain, the proxy's
/// own wait for the lock and the health check ends, so the proxy gives up
/// first and never switches to a container meridian-node is about to
/// discard.
const WAIT_MARGIN: Duration = Duration::from_secs(15);

/// A proxy to replace, as [`Proxy::outdated`] found it.
#[derive(Debug)]
pub struct Upgrade {
    /// The image it runs.
    old: String,
    /// Whether the new one starts beside it: it runs, in the holder's
    /// network as it should be. Else it stops first, and the node takes no
    /// traffic until the new one answers.
    pub beside: bool,
}

/// The proxy's container on this host, run from `image`, and its control
/// socket.
#[derive(Debug)]
pub struct Proxy<'a> {
    pub engine: &'a Engine,
    pub image: &'a str,
    pub control: &'a ControlClient,
    /// What Meridian last said of the mesh, which a proxy is given as soon
    /// as it is made; none before Meridian has said, when a new proxy keeps
    /// the mesh it saved.
    pub offline: Option<&'a Offline>,
    /// Its address on [`NETWORK`], [`address`]; none on a server with no
    /// subnet, or before Meridian has said, when Docker picks one.
    pub address: Option<Ipv4Addr>,
}

/// The proxy's address on [`NETWORK`]: the last host of this node's
/// `subnet`, which Docker gives no other container while there are
/// fewer of them than the subnet has room for. Being the same each time
/// the holder is made, it is the address the other nodes already route
/// this node's domains to and trust the forwarding headers of, while
/// Meridian can't tell them another as well. None with no subnet, where
/// the network is on Docker's own pool, which takes no address of ours.
pub fn address(subnet: &str) -> Option<Ipv4Addr> {
    last_host(subnet)
}

impl Proxy<'_> {
    /// Makes the proxy run and answer on its control socket: makes the
    /// holder as it should be, and the proxy in its network when there is
    /// none, pulling its image first, and starts a stopped one. A running
    /// one is never replaced, [`Proxy::upgrade`] does that, unless its
    /// holder went: one made before the holder is left serving as it is.
    /// One that never answers is an error. The network is the pass's to
    /// make, on this node's subnet.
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
            // In a network that is gone: made again in the holder's.
            self.engine.remove(&proxy.id).await?;
        }
        self.engine.pull(self.image, None, shutdown).await?;
        self.create(PROXY_NAME, self.image, &holder.id, shutdown)
            .await
    }

    /// What is left of an upgrade cut short: a new proxy that never took
    /// over is removed, or named the proxy when the old one is gone, and
    /// an old one that was being stopped is removed.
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

    /// The holder, running as [`Proxy::holder_spec`] makes it: started when
    /// stopped, and made when there is none, or again when it was made
    /// otherwise, such as at another address, which leaves the proxy in it
    /// without a network until it is made again too.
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

    /// The proxy when it must be replaced with one from the configured
    /// image and [`Proxy::spec`], having been made otherwise, such as from
    /// another image, or not in the holder's network as it should be; none
    /// when it is as meridian-node makes it, or when there is none, which
    /// [`Proxy::ensure`] makes. The configured image is pulled first, so a
    /// failed pull changes nothing.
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

    /// Replaces the proxy, as [`Proxy::outdated`] found it, with one from
    /// the configured image and [`Proxy::spec`]; the proxy's volumes keep
    /// its routes. Beside the old one when it can: the old one serves until
    /// the new one answers, and goes on serving when it never does. Else
    /// the old one stops first, and when the new one won't run or never
    /// answers, one from the old image takes its place, so a proxy answers
    /// again. Call that one when no deploy is running, with the node's
    /// tunnel connectors stopped: until a proxy answers, they would only
    /// fail this node's share of Cloudflare's requests.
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
            // Shutting down: the new one may yet answer, and the next start
            // looks again.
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
        // Unless the new proxy or the holder runs it too.
        if let Err(err) = self.engine.remove_image(old).await {
            tracing::debug!("{}", report(&err));
        }
        Ok(())
    }

    /// Starts a proxy from the configured image beside the running one, in
    /// the holder's network, and once it answers on the control socket,
    /// names it the proxy and stops the old one, which finishes what it has
    /// in flight. One that never answers is removed: the old one serves on.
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

    /// Stops and removes the proxy, when there is one, and makes one from
    /// `image` in its place, in the holder's network, which is made again
    /// when it was made otherwise.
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

    /// Makes and starts a proxy named `name` from `image`, in the network of
    /// the holder `holder`, waits until it answers on the control socket,
    /// and gives it the mesh.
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

    /// How meridian-node makes a proxy from `image`: in the network of the
    /// holder `holder`, its routes and control socket in volumes that
    /// outlive the container, given as long to stop as it drains for, with
    /// [`PROXY_LABEL`] and `instance`, which it answers `GET /instance`
    /// with. It publishes no port on the host: the tunnel connector reaches
    /// it on the units' network and the other nodes over the tailnet, so
    /// nothing reaches a site past Cloudflare.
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

    /// How meridian-node makes the holder from `image`: on [`NETWORK`] at
    /// `address`, with [`PROXY_NAME`] as its alias, running
    /// `meridian-proxy hold`, without the image's health check, with
    /// [`HOLDER_LABEL`]. The image is not in the hash: the holder never
    /// needs another.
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
            // The image's checks the proxy, which the holder doesn't run.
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

    /// Where the other nodes reach the proxy's peer listener: the holder's
    /// address on [`NETWORK`], or that of a proxy made before the holder;
    /// none while no proxy runs.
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

    /// Waits until the control socket answers: from the proxy made with
    /// `instance`, when given, so a new proxy has it up before it is taken
    /// for one that serves, and the old one isn't taken for it.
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

    /// Health-checks `switch.target`, then points the service at it and
    /// drains the old target. The proxy's wait for the switch ends before
    /// meridian-node stops waiting for it, which also covers the drain.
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

    /// The target the proxy routes `service` to; none when it doesn't know the
    /// service. Not cancellable: it runs after a deploy was interrupted.
    pub async fn target(&self, service: &str) -> Result<Option<String>, ProxyError> {
        let services: Vec<Service> = self
            .control("list", CONTROL_TIMEOUT, self.control.list())
            .await?;
        Ok(services
            .into_iter()
            .find(|s| s.name == service)
            .map(|s| s.target))
    }

    /// Stops routing `service`; one the proxy doesn't know is fine. The
    /// proxy answers once the service's requests have drained.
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

    /// Stops routing every service whose target is one of the containers
    /// `ids`, whatever it is called, so no route outlives what it points at.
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

    /// Replaces the proxy's remote routes, peers and region.
    pub async fn set_mesh(&self, mesh: &Mesh) -> Result<(), ProxyError> {
        self.control("mesh", CONTROL_TIMEOUT, self.control.set_mesh(mesh))
            .await
    }

    /// One control call, within `after`.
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

/// `duration` in whole milliseconds, as the control API takes it.
fn millis(duration: Duration) -> u64 {
    u64::try_from(duration.as_millis()).unwrap_or(u64::MAX)
}

/// The volumes every proxy mounts: its routes, and its control socket's
/// directory.
const PROXY_BINDS: [&str; 2] = [
    "meridian_proxy_state:/var/lib/meridian-proxy",
    "meridian_proxy_run:/run/meridian-proxy",
];

/// A hash of how meridian-node makes a proxy, [`Proxy::spec`] but for the
/// image, which is told by its id, the holder, and the instance.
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

/// Whether `proxy` is in another container's network: one made before the
/// holder is not.
fn joined(proxy: &Details) -> bool {
    proxy.network_mode.starts_with("container:")
}

/// Whether `proxy` is in the network `holder` has now: joined to it, and
/// started since it did, when it runs.
fn joins(proxy: &Details, holder: &Details) -> bool {
    proxy.network_mode == format!("container:{}", holder.id)
        && (proxy.state != State::Running || proxy.started() >= holder.started())
}
