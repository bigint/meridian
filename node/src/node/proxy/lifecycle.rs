use meridian_proto::container::{PROXY_LABEL, PROXY_NAME};
use meridian_proto::proxy::STOP_TIMEOUT as PROXY_STOP_TIMEOUT;
use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

use super::spec::made;
use super::{
    HOLDER_LABEL, HOLDER_NAME, NETWORK, NEXT_NAME, OLD_NAME, Proxy, ProxyError, READY_INTERVAL,
    READY_TIMEOUT, Upgrade,
};
use crate::node::docker::{Details, DockerError, State};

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
}

fn joined(proxy: &Details) -> bool {
    proxy.network_mode.starts_with("container:")
}

fn joins(proxy: &Details, holder: &Details) -> bool {
    proxy.network_mode == format!("container:{}", holder.id)
        && (proxy.state != State::Running || proxy.started() >= holder.started())
}
