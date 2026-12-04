//! The proxy on this host: its container, which meridian-node makes, starts and
//! upgrades, and its command line, which meridian-node runs inside it with
//! `docker exec meridian-proxy meridian-proxy …` to route services.

use std::collections::{BTreeMap, HashMap};
use std::time::Duration;

use meridian_proto::container::PROXY_NAME;
use meridian_proto::duration::format_duration;
use tokio_util::sync::CancellationToken;

use super::docker::{DockerError, Engine, ExecOutput, Restart, Spec, State};

/// The bridge the proxy and every unit's container join. On the mesh it is
/// made on this server's container subnet, so other servers route to it.
pub const NETWORK: &str = "meridian";
/// How long a container has to stop before Docker kills it.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(30);
/// How long a fresh proxy has to answer `meridian-proxy list`.
const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(500);
/// How long `meridian-proxy list` may take after a deploy went wrong.
/// How long a `meridian-proxy list`, `remove` or `remote` may take: a proxy whose
/// control socket accepts but never answers mustn't hold up the pass.
const CONTROL_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum ProxyError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error("meridian-proxy {command}: exit {code}: {output}")]
    Exit {
        command: &'static str,
        code: i64,
        output: String,
    },
    #[error("meridian-proxy {0} gave no answer within {limit}", limit = format_duration(CONTROL_TIMEOUT))]
    TimedOut(&'static str),
    #[error("{PROXY_NAME} not ready after {}", format_duration(READY_TIMEOUT))]
    NotReady(#[source] Box<ProxyError>),
    #[error("interrupted")]
    Cancelled,
}

impl ProxyError {
    fn exit(command: &'static str, out: &ExecOutput) -> Self {
        Self::Exit {
            command,
            code: out.code,
            output: out.output.trim_end().to_owned(),
        }
    }
}

/// What `meridian-proxy deploy` was asked to do.
#[derive(Debug)]
pub struct Switch<'a> {
    pub service: &'a str,
    /// `<container>:<port>`.
    pub target: &'a str,
    pub hosts: &'a [String],
    pub health_path: &'a str,
    pub health_timeout: Duration,
}

/// `meridian-proxy deploy` failed. It may still have switched: ask [`the proxy::target`].
#[derive(Debug, thiserror::Error)]
pub enum SwitchError {
    /// The exec broke off or timed out; the proxy may still be running it.
    #[error("meridian-proxy deploy {service}")]
    Exec {
        service: String,
        #[source]
        source: DockerError,
    },
    #[error("meridian-proxy deploy {service}: gave no answer within {}", format_duration(*bound))]
    TimedOut { service: String, bound: Duration },
    #[error("meridian-proxy deploy {service}: interrupted")]
    Cancelled { service: String },
    /// The proxy answered no; with `--wait` that can still be after the swap,
    /// while the old target drains.
    #[error("meridian-proxy deploy {service}: exit {code}: {output}")]
    Exit {
        service: String,
        code: i64,
        output: String,
    },
}

/// Added to a deploy's health timeout to bound `meridian-proxy deploy`.
const EXEC_SLACK: Duration = Duration::from_secs(60);
/// How much sooner than meridian-node's bound the proxy's own `--wait` ends. Docker
/// doesn't kill an exec when its client goes away, so the proxy gives up first,
/// and so doesn't switch to a container meridian-node is about to discard.
const WAIT_MARGIN: Duration = Duration::from_secs(15);

/// The proxy's container on this host, run from `image`.
#[derive(Debug, Clone, Copy)]
pub struct Proxy<'a> {
    pub engine: &'a Engine,
    pub image: &'a str,
}

impl Proxy<'_> {
    /// Makes the proxy run: creates it when there is none, pulling its image
    /// first, and starts a stopped one. A running one is never replaced:
    /// [`the proxy::upgrade`] does that.
    pub async fn ensure(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        match self.engine.inspect(PROXY_NAME).await? {
            Some(proxy) if proxy.state == State::Running => Ok(()),
            Some(proxy) => {
                self.engine.start(&proxy.id).await?;
                tracing::info!("started {PROXY_NAME}");
                self.wait_ready(shutdown).await
            }
            None => {
                self.engine.pull(self.image, shutdown).await?;
                self.create(shutdown).await
            }
        }
    }

    /// Replaces the proxy with one from the configured image when it runs
    /// another. The new image is pulled before the old proxy stops, so a
    /// failed pull changes nothing, and the proxy's volumes keep its routes.
    /// A proxy run with `--rm` is the installer's, on a control server,
    /// and left to it; a missing one is left to the first deploy. Call it
    /// when no deploy is running.
    pub async fn upgrade(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        let Some(proxy) = self.engine.inspect(PROXY_NAME).await? else {
            return Ok(());
        };
        if proxy.auto_remove {
            return Ok(());
        }
        self.engine.pull(self.image, shutdown).await?;
        if proxy.image_id == self.engine.image_id(self.image).await? {
            return Ok(());
        }
        tracing::warn!(
            "replacing {PROXY_NAME} with {}; traffic on this server pauses until it is up",
            self.image
        );
        if proxy.state == State::Running {
            self.engine.stop(&proxy.id, STOP_TIMEOUT).await?;
        }
        self.engine.remove(&proxy.id).await?;
        self.create(shutdown).await
    }

    async fn create(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        self.engine.ensure_network(NETWORK, None).await?;
        let id = self.engine.create(PROXY_NAME, self.spec()).await?;
        self.engine.start(&id).await?;
        tracing::info!("started {PROXY_NAME} ({})", self.image);
        self.wait_ready(shutdown).await
    }

    /// How meridian-node makes the proxy: on the units' network, serving the host's
    /// ports 80 and 443, its routes and control socket in volumes that
    /// outlive the container.
    fn spec(&self) -> Spec {
        Spec {
            image: self.image.to_owned(),
            cmd: Vec::new(),
            env: Vec::new(),
            labels: HashMap::new(),
            binds: vec![
                "meridian_proxy_state:/var/lib/meridian-proxy".to_owned(),
                "meridian_proxy_run:/run/meridian-proxy".to_owned(),
            ],
            ports: vec![80, 443],
            network: NETWORK.to_owned(),
            restart: Restart::UnlessStopped,
        }
    }

    /// Waits until `meridian-proxy list` answers, so a fresh proxy has its control
    /// socket up before the first `meridian-proxy deploy`.
    async fn wait_ready(&self, shutdown: &CancellationToken) -> Result<(), ProxyError> {
        let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
        loop {
            let asked = self.engine.exec(PROXY_NAME, &["meridian-proxy", "list"]);
            let left = deadline.saturating_duration_since(tokio::time::Instant::now());
            let answered = tokio::time::timeout(left, asked)
                .await
                .map_err(|_| ProxyError::TimedOut("list"))
                .and_then(|out| out.map_err(ProxyError::from));
            let last = match answered {
                Ok(out) if out.code == 0 => return Ok(()),
                Ok(out) => ProxyError::exit("list", &out),
                Err(err) => err,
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

    /// Health-checks `switch.target`, then points the service at it. The proxy
    /// gives up on its own before meridian-node stops waiting for it.
    pub async fn deploy(
        &self,
        switch: &Switch<'_>,
        shutdown: &CancellationToken,
    ) -> Result<(), SwitchError> {
        let bound = switch.health_timeout + EXEC_SLACK;
        let health_timeout = format_duration(switch.health_timeout);
        let wait = format_duration(bound.saturating_sub(WAIT_MARGIN));
        let mut cmd = vec![
            "meridian-proxy",
            "deploy",
            switch.service,
            "--target",
            switch.target,
        ];
        for host in switch.hosts {
            cmd.extend(["--host", host]);
        }
        cmd.extend(["--health-path", switch.health_path]);
        cmd.extend(["--health-timeout", &health_timeout, "--wait", &wait]);

        let service = || switch.service.to_owned();
        let exec = tokio::time::timeout(bound, self.engine.exec(PROXY_NAME, &cmd));
        let out = match shutdown.run_until_cancelled(exec).await {
            None => return Err(SwitchError::Cancelled { service: service() }),
            Some(Err(_)) => {
                return Err(SwitchError::TimedOut {
                    service: service(),
                    bound,
                });
            }
            Some(Ok(Err(source))) => {
                return Err(SwitchError::Exec {
                    service: service(),
                    source,
                });
            }
            Some(Ok(Ok(out))) => out,
        };
        if out.code == 0 {
            return Ok(());
        }
        Err(SwitchError::Exit {
            service: service(),
            code: out.code,
            output: out.output.trim_end().to_owned(),
        })
    }

    /// The target the proxy routes `service` to; none when it doesn't know the
    /// service. Not cancellable: it runs after a deploy was interrupted.
    pub async fn target(&self, service: &str) -> Result<Option<String>, ProxyError> {
        let out = self.control("list", &["meridian-proxy", "list"]).await?;
        if out.code != 0 {
            return Err(ProxyError::exit("list", &out));
        }
        // `<name>\t<target>\t<hosts>` per line.
        Ok(out.output.lines().find_map(|line| {
            let mut fields = line.split('\t');
            (fields.next() == Some(service))
                .then(|| fields.next())
                .flatten()
                .map(str::to_owned)
        }))
    }

    /// Stops routing `service`; one proxy doesn't know is fine.
    pub async fn remove(&self, service: &str) -> Result<(), ProxyError> {
        let out = self
            .control("remove", &["meridian-proxy", "remove", service])
            .await?;
        // The proxy's exact answer for a service it doesn't know.
        let unknown = format!("meridian-proxy: no service {service:?}");
        if out.code == 0 || out.output.trim() == unknown {
            return Ok(());
        }
        Err(ProxyError::exit("remove", &out))
    }

    /// Replaces the proxy's remote routes with `routes`.
    pub async fn set_remote(
        &self,
        routes: &BTreeMap<String, Vec<String>>,
    ) -> Result<(), ProxyError> {
        let routes: Vec<String> = routes
            .iter()
            .map(|(host, addrs)| format!("{host}={}", addrs.join(",")))
            .collect();
        let mut cmd = vec!["meridian-proxy", "remote"];
        cmd.extend(routes.iter().map(String::as_str));
        let out = self.control("remote", &cmd).await?;
        if out.code != 0 {
            return Err(ProxyError::exit("remote", &out));
        }
        Ok(())
    }

    /// Runs one of the proxy's control commands, within [`CONTROL_TIMEOUT`].
    async fn control(&self, name: &'static str, cmd: &[&str]) -> Result<ExecOutput, ProxyError> {
        tokio::time::timeout(CONTROL_TIMEOUT, self.engine.exec(PROXY_NAME, cmd))
            .await
            .map_err(|_| ProxyError::TimedOut(name))?
            .map_err(ProxyError::from)
    }
}
