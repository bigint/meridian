//! A container replaced without a gap: the next one starts beside it, under its own name, then
//! takes the container's name, and the one it replaced goes. A swap cut short is finished on the
//! next start.

use std::time::Duration;

use super::super::{DockerError, Engine};

/// The names one swap moves through.
#[derive(Debug, Clone, Copy)]
pub struct Swap {
    pub name: &'static str,
    /// The new one, until it takes `name`.
    pub next: &'static str,
    /// The replaced one, until it's gone.
    pub old: &'static str,
}

impl Engine {
    /// A next with no current one takes the name; otherwise it goes, as does any old one.
    pub async fn recover(&self, swap: Swap) -> Result<(), DockerError> {
        if let Some(next) = self.inspect(swap.next).await? {
            if self.inspect(swap.name).await?.is_some() {
                self.remove(&next.id).await?;
            } else {
                self.rename(&next.id, swap.name).await?;
            }
        }
        if let Some(old) = self.inspect(swap.old).await? {
            self.remove(&old.id).await?;
        }
        Ok(())
    }

    /// The next one, ready under `swap.next`, takes the name from `current`, which then stops and goes.
    pub async fn take_over(
        &self,
        swap: Swap,
        current: &str,
        stop: Duration,
    ) -> Result<(), DockerError> {
        self.rename(current, swap.old).await?;
        self.rename(swap.next, swap.name).await?;
        tracing::info!("the new {} took over: stopping the old one", swap.name);
        self.stop(current, stop).await?;
        self.remove(current).await
    }
}
