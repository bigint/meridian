use std::net::IpAddr;

use meridian_proto::node::{MAX_ERROR_BYTES, Unit, UnitStatus};
use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::{Node, PassError};
use crate::meridian::cut;
use crate::node::deploy::{self, Deployer, Target};
use crate::node::moves::MoveError;
use crate::node::state::{Offline, Outcome, UnitRecord};

#[derive(Debug, thiserror::Error)]
enum ApplyError {
    #[error("make its volume from the old node's data")]
    Move(#[from] MoveError),
    #[error(transparent)]
    Deploy(#[from] deploy::DeployError),
}

impl Node {
    pub(super) async fn apply(&mut self, unit: &Unit, offline: &Offline) -> Result<(), PassError> {
        let fingerprint = unit.fingerprint.clone();
        let Target { app, reference, .. } = Target::new(unit);
        // The last unit's outcome goes in the same post as this one's start.
        let replaced = self.mark_applying(unit, &reference);
        self.flush().await?;
        tracing::info!(
            unit = %unit.key,
            "applying deployment {} ({})",
            unit.deployment,
            unit.image
        );

        let restored = self.restore(unit).await;
        self.check_cancelled()?;
        self.store.save(&self.state).await?;
        let deployed: Result<(), ApplyError> = match restored {
            Ok(()) => self.deployer().deploy(unit).await.map_err(ApplyError::from),
            Err(err) => Err(err.into()),
        };
        // Interrupted: the state stays, so the next run applies the unit again.
        self.check_cancelled()?;
        // Docker keeps it while a container still uses it.
        if let Some(image) = replaced
            && let Err(err) = self.engine.remove_image(&image).await
        {
            tracing::warn!(unit = %unit.key, "{}", report(&err));
        }

        let (outcome, error) = outcome(unit, &deployed);
        let serving = self.serving().await;
        let address = serving
            .as_ref()
            .and_then(|serving| serving.get(&app))
            .map(ToString::to_string);
        self.record(
            &unit.key,
            unit.deployment,
            outcome.status(),
            error.as_deref(),
            address.as_deref(),
        );
        self.state.units.insert(
            unit.key.clone(),
            UnitRecord {
                service: unit.service,
                deployment: unit.deployment,
                app,
                fingerprint,
                outcome,
                error,
                address,
                image: Some(reference),
            },
        );
        self.refresh(offline, serving.as_ref()).await;
        Ok(self.store.save(&self.state).await?)
    }

    fn mark_applying(&mut self, unit: &Unit, reference: &str) -> Option<String> {
        let previous = self.state.units.get(&unit.key);
        // Whatever served it still does while the new version starts.
        let address = previous.and_then(|record| record.address.clone());
        // Nothing else would ever remove the last apply's image.
        let replaced = previous
            .and_then(|record| record.image.clone())
            .filter(|image| *image != reference);
        self.record(
            &unit.key,
            unit.deployment,
            UnitStatus::Applying,
            None,
            address.as_deref(),
        );
        replaced
    }

    fn deployer(&self) -> Deployer<'_> {
        Deployer {
            engine: &self.engine,
            proxy: self.proxy(),
            shutdown: &self.shutdown,
            dns: self.gateway.map(IpAddr::V4),
            resolver: self.gateway.is_some().then_some(&self.dns),
            firewall: &self.firewall,
        }
    }

    // A unit whose app isn't a service's is only forgotten: its containers are someone else's.
    pub(super) async fn remove(
        &mut self,
        key: &str,
        mut record: UnitRecord,
    ) -> Result<(), PassError> {
        let removed = if record
            .app
            .starts_with(meridian_proto::container::APP_PREFIX)
        {
            deploy::remove(&self.engine, self.proxy(), &record.app).await
        } else {
            tracing::info!(unit = %key, "not a service's (app {:?}); forgotten, left running", record.app);
            Ok(())
        };
        self.check_cancelled()?;
        match removed {
            Ok(()) => {
                // A failed deployment's image, which no removed container took with it.
                if let Some(image) = &record.image
                    && let Err(err) = self.engine.remove_image(image).await
                {
                    tracing::warn!(unit = %key, "{}", report(&err));
                }
                self.state.units.remove(key);
                self.record(key, record.deployment, UnitStatus::Removed, None, None);
                self.store.save(&self.state).await?;
                tracing::info!(unit = %key, "removed");
            }
            Err(err) => {
                let error = cut(&report(&err), MAX_ERROR_BYTES).to_owned();
                tracing::warn!(unit = %key, "remove failed: {error}");
                record.outcome = Outcome::Failed {
                    at: OffsetDateTime::now_utc(),
                };
                record.error = Some(error.clone());
                self.record(
                    key,
                    record.deployment,
                    UnitStatus::Failed,
                    Some(&error),
                    record.address.as_deref(),
                );
                self.state.units.insert(key.to_owned(), record);
                self.store.save(&self.state).await?;
            }
        }
        Ok(())
    }
}

fn outcome(unit: &Unit, deployed: &Result<(), ApplyError>) -> (Outcome, Option<String>) {
    match deployed {
        Ok(()) => {
            tracing::info!(unit = %unit.key, "succeeded");
            (Outcome::Succeeded, None)
        }
        Err(err) => {
            let error = cut(&report(err), MAX_ERROR_BYTES).to_owned();
            tracing::warn!(unit = %unit.key, "failed: {error}");
            let at = OffsetDateTime::now_utc();
            (Outcome::Failed { at }, Some(error))
        }
    }
}
