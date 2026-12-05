//! The proxy on this host: its container, which meridian-node makes, starts and
//! upgrades, and its control socket, which meridian-node calls to route
//! services. The socket's directory is a volume meridian-node and the proxy
//! both mount.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;

use meridian_proto::container::PROXY_NAME;
use meridian_proto::duration::format_duration;
use meridian_proto::proxy::client::{ControlClient, ControlError};
use meridian_proto::proxy::{
    DRAIN_TIMEOUT as DRAIN, DeployRequest, Routes, STOP_TIMEOUT as PROXY_STOP_TIMEOUT, Service,
};
use meridian_proto::runtime::report;
use meridian_proto::sha256_hex;
use reqwest::StatusCode;
use tokio_util::sync::CancellationToken;

use super::docker::{DockerError, Engine, Limits, Restart, Spec, State, last_host};
use crate::docker::short;

/// The bridge the proxy and every unit's container join. On a node it is
/// made on the node's container subnet, which the tailnet routes to it.
pub const NETWORK: &str = "meridian";
/// Holds a hash of how meridian-node made the proxy, [`Proxy::spec`], so
/// [`Proxy::upgrade`] replaces one made otherwise, as one from another
/// image.
const HASH_LABEL: &str = "meridian.proxy.hash";
/// How long a container has to stop before Docker kills it.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(30);
/// How long a fresh proxy has to answer on its control socket.
const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(500);
/// How long a list or remote-routes call may take: a proxy whose control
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

/// The proxy's container on this host, run from `image`, and its control
/// socket.
#[derive(Debug)]
pub struct Proxy<'a> {
    pub engine: &'a Engine,
    pub image: &'a str,
    pub control: &'a ControlClient,
    /// The peers a proxy is given as soon as it is made, since a fresh
    /// one trusts none; none before Meridian has said, when a new proxy
    /// keeps those it saved.
    pub peers: Option<&'a [IpAddr]>,
    /// Its address on [`NETWORK`], [`address`]; none on a server with no
    /// subnet, or before Meridian has said, when Docker picks one.
    pub address: Option<Ipv4Addr>,
}

/// The proxy's address on [`NETWORK`]: the last host of this node's
/// `subnet`, which Docker gives no other container while there are
/// fewer of them than the subnet has room for. Being the same each time
/// the proxy is made, by an upgrade too, it is the address the other nodes
/// already route this node's domains to and trust the forwarding headers
/// of, while Meridian can't tell them another as well. None with no
/// subnet, where the network is on Docker's own pool, which takes no
/// address of ours.
pub fn address(subnet: &str) -> Option<Ipv4Addr> {
    last_host(subnet)
}

impl Proxy<'_> {
    /// Makes the proxy run and answer on its control socket: creates it
    /// when there is none, pulling its image first, and starts a stopped
    /// one. A running one is never replaced, [`Proxy::upgrade`] does that,
    /// and one that never answers is an error. One not on [`NETWORK`], such
    /// as the installer's, is attached to it at [`Proxy::address`], so it
    /// reaches the units. The network is the pass's to make, on this
    /// node's subnet.
    pub async fn ensure(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        match self.engine.inspect(PROXY_NAME).await? {
            Some(proxy) if proxy.state == State::Running => {
                if !proxy.addresses.contains_key(NETWORK) {
                    self.engine
                        .connect_network(NETWORK, &proxy.id, self.address)
                        .await?;
                    tracing::info!("attached {PROXY_NAME} to {NETWORK}");
                }
            }
            Some(proxy) => {
                self.engine.start(&proxy.id).await?;
                tracing::info!("started {PROXY_NAME}");
            }
            None => {
                self.engine.pull(self.image, None, shutdown).await?;
                return self.create(self.image, shutdown).await;
            }
        }
        self.wait_ready(shutdown).await
    }

    /// The image the proxy runs when it must be replaced with one from the
    /// configured image and [`Proxy::spec`], having been made otherwise,
    /// such as from another image or at another address on [`NETWORK`]
    /// than [`Proxy::address`]; none when it is as meridian-node makes it,
    /// when it is the installer's, run with `--rm` on a control server
    /// and left to it, or when there is none, which [`Proxy::ensure`] makes
    /// from the configured image. The configured image is pulled first, so
    /// a failed pull changes nothing.
    pub async fn outdated(
        &self,
        shutdown: &CancellationToken,
    ) -> Result<Option<String>, ProxyError> {
        let Some(proxy) = self.engine.inspect(PROXY_NAME).await? else {
            return Ok(None);
        };
        if proxy.auto_remove {
            return Ok(None);
        }
        self.engine.pull(self.image, None, shutdown).await?;
        // A stopped one has no address to tell: it gets the one it was made
        // with when it starts.
        let moved = self.address.is_some_and(|want| {
            proxy
                .addresses
                .get(NETWORK)
                .is_some_and(|have| *have != want.to_string())
        });
        if !moved
            && proxy.image_id == self.engine.image_id(self.image).await?
            && proxy.labels.get(HASH_LABEL) == Self::spec(self.image, None).labels.get(HASH_LABEL)
        {
            return Ok(None);
        }
        Ok(Some(proxy.image_id))
    }

    /// Replaces the proxy, which runs image `old` as [`Proxy::outdated`]
    /// said, with one from the configured image and [`Proxy::spec`]; the
    /// proxy's volumes keep its routes. When the new one won't run or never
    /// answers on its control socket, one from `old` takes its place, so a
    /// proxy answers again; `old` goes once the new one answers. Call it
    /// when no deploy is running, with the node's tunnel connectors
    /// stopped: until a proxy answers, they would only fail this node's
    /// share of Cloudflare's requests.
    pub async fn upgrade(&self, old: &str, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        tracing::info!("replacing {PROXY_NAME} with {}", self.image);
        if let Err(err) = self.replace(self.image, shutdown).await {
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
        // Unless the new proxy runs it too.
        if let Err(err) = self.engine.remove_image(old).await {
            tracing::warn!("{}", report(&err));
        }
        Ok(())
    }

    /// Stops and removes the proxy, when there is one, and makes one from
    /// `image` in its place.
    async fn replace(&self, image: &str, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        if let Some(proxy) = self.engine.inspect(PROXY_NAME).await? {
            if proxy.state == State::Running {
                self.engine.stop(&proxy.id, PROXY_STOP_TIMEOUT).await?;
            }
            self.engine.remove(&proxy.id).await?;
        }
        self.create(image, shutdown).await
    }

    /// Makes and starts the proxy from `image`, and waits until it answers.
    async fn create(&self, image: &str, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        let id = self
            .engine
            .create(PROXY_NAME, Self::spec(image, self.address))
            .await?;
        self.engine.start(&id).await?;
        tracing::info!("started {PROXY_NAME} ({image})");
        self.wait_ready(shutdown).await?;
        if let Some(peers) = self.peers {
            self.set_peers(peers).await?;
        }
        Ok(())
    }

    /// How meridian-node makes the proxy from `image`: on the units'
    /// network at `address`, its routes and control socket in volumes that
    /// outlive the container, given as long to stop as it drains for, with
    /// [`HASH_LABEL`]. It publishes no port on the host: the tunnel
    /// connector reaches it on the units' network and the other nodes over
    /// the tailnet, so nothing reaches a site past Cloudflare. The address is
    /// not in the hash: [`Proxy::outdated`] compares the proxy's own.
    fn spec(image: &str, address: Option<Ipv4Addr>) -> Spec {
        let spec = Spec {
            image: image.to_owned(),
            cmd: Vec::new(),
            env: Vec::new(),
            labels: HashMap::new(),
            binds: vec![
                "meridian_proxy_state:/var/lib/meridian-proxy".to_owned(),
                "meridian_proxy_run:/run/meridian-proxy".to_owned(),
            ],
            network: NETWORK.to_owned(),
            address,
            aliases: Vec::new(),
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
            stop_timeout: Some(PROXY_STOP_TIMEOUT),
            limits: Limits::default(),
        };
        // Everything but the image, which is told by its id.
        let made = format!(
            "{:?}",
            (
                &spec.cmd,
                &spec.env,
                &spec.binds,
                &spec.network,
                &spec.dns,
                spec.restart,
                &spec.cap_drop,
                spec.stop_timeout,
            )
        );
        let mut hash = sha256_hex(made.as_bytes());
        hash.truncate(32);
        Spec {
            labels: HashMap::from([(HASH_LABEL.to_owned(), hash)]),
            ..spec
        }
    }

    /// Waits until the control socket answers, so a fresh proxy has it up
    /// before the first deploy, and one that never does isn't taken for
    /// one that serves.
    async fn wait_ready(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
        loop {
            let left = deadline.saturating_duration_since(tokio::time::Instant::now());
            let last = match tokio::time::timeout(left, self.control.list()).await {
                Ok(Ok(_)) => return Ok(()),
                Ok(Err(source)) => ProxyError::Control {
                    call: "list",
                    source,
                },
                Err(_) => ProxyError::TimedOut {
                    call: "list",
                    after: left,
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
            health_timeout: Some(format_duration(switch.health_timeout)),
            drain_timeout: Some(format_duration(DRAIN)),
            wait: Some(format_duration(bound.saturating_sub(DRAIN + WAIT_MARGIN))),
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

    /// Replaces the proxy's remote routes with `routes`.
    pub async fn set_remote(
        &self,
        routes: &BTreeMap<String, Vec<String>>,
    ) -> Result<(), ProxyError> {
        let routes: Routes = routes
            .iter()
            .map(|(host, addrs)| (host.clone(), addrs.clone()))
            .collect();
        self.control("remote", CONTROL_TIMEOUT, self.control.set_remote(&routes))
            .await
    }

    /// Replaces the addresses whose forwarding headers the proxy's peer
    /// listener believes.
    pub async fn set_peers(&self, peers: &[IpAddr]) -> Result<(), ProxyError> {
        self.control("peers", CONTROL_TIMEOUT, self.control.set_peers(peers))
            .await
    }

    /// Replaces the node's region, its hop in each request's
    /// `X-Meridian-Trace`.
    pub async fn set_region(&self, region: &str) -> Result<(), ProxyError> {
        self.control("region", CONTROL_TIMEOUT, self.control.set_region(region))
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
