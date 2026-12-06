//! Deleting the volumes of deleted services. Removing a unit keeps its
//! service's volume; only when Meridian lists the service as deleted does
//! the volume go, with the data in it, and only once no container uses it.
//! Best effort: what can't be done now is tried again next pass.

use std::collections::BTreeSet;
use uuid::Uuid;

use meridian_proto::container::{APP_LABEL, SERVICE_ID_LABEL, app_name};
use meridian_proto::node::{Desired, volume_name};
use meridian_proto::runtime::report;

use super::docker::{DockerError, State};
use super::reconcile::Node;

/// What became of a deleted service's volume.
enum Dropped {
    /// There was none on this host.
    Absent,
    /// It was deleted.
    Deleted,
    /// It stays, for this reason, until a later pass.
    Kept(String),
}

impl Node {
    /// Deletes the volume of each service `desired` lists as deleted that
    /// this node runs no unit of, after removing that service's own stopped
    /// containers. A volume another container uses, or a service with a
    /// container still running, keeps it. Each outcome is logged once.
    pub(super) async fn drop_volumes(&mut self, desired: &Desired) {
        let listed: BTreeSet<Uuid> = desired.drop_volumes.iter().copied().collect();
        self.volumes_dropped
            .retain(|service| listed.contains(service));
        self.volumes_kept
            .retain(|service, _| listed.contains(service));
        if listed.is_empty() {
            return;
        }
        let running: BTreeSet<Uuid> = desired
            .units
            .iter()
            .map(|unit| unit.service)
            .chain(self.state.units.values().map(|record| record.service))
            .collect();
        for service in listed {
            if self.shutdown.is_cancelled() {
                return;
            }
            if running.contains(&service) || self.volumes_dropped.contains(&service) {
                continue;
            }
            let volume = volume_name(service);
            let kept = match self.drop_volume(service, &volume).await {
                Ok(Dropped::Absent) => None,
                Ok(Dropped::Deleted) => {
                    tracing::info!("deleted volume {volume} of deleted service {service}");
                    None
                }
                Ok(Dropped::Kept(reason)) => Some(reason),
                Err(err) => Some(report(&err)),
            };
            match kept {
                None => {
                    self.volumes_kept.remove(&service);
                    self.volumes_dropped.insert(service);
                }
                Some(reason) => {
                    if self.volumes_kept.get(&service) != Some(&reason) {
                        tracing::warn!(
                            "volume {volume} of deleted service {service} kept: {reason}"
                        );
                        self.volumes_kept.insert(service, reason);
                    }
                }
            }
        }
    }

    /// Deletes `volume`, deleted `service`'s, once its stopped containers
    /// are removed; keeps it while one of them still runs or another
    /// container uses it.
    async fn drop_volume(&self, service: Uuid, volume: &str) -> Result<Dropped, DockerError> {
        if !self.engine.volume_exists(volume).await? {
            return Ok(Dropped::Absent);
        }
        let id = service.to_string();
        let app = app_name(service);
        let containers = self
            .engine
            .list(&[(SERVICE_ID_LABEL, &id), (APP_LABEL, &app)])
            .await?;
        if let Some(container) = containers.iter().find(|container| {
            !matches!(
                container.state,
                State::Created | State::Exited | State::Dead
            )
        }) {
            return Ok(Dropped::Kept(format!(
                "its container {} is {}",
                container.name,
                container.state.as_str()
            )));
        }
        for container in &containers {
            self.engine.remove(&container.id).await?;
        }
        match self.engine.remove_volume(volume).await {
            Ok(()) => Ok(Dropped::Deleted),
            Err(DockerError::VolumeInUse { .. }) => {
                Ok(Dropped::Kept("another container uses it".to_owned()))
            }
            Err(err) => Err(err),
        }
    }
}
