use std::collections::BTreeSet;
use uuid::Uuid;

use meridian_proto::node::{Desired, Unit, volume_name};
use meridian_proto::runtime::report;

use super::docker::{DockerError, State};
use super::reconcile::Node;

enum Dropped {
    Absent,
    Deleted,
    Kept(String),
}

impl Node {
    /// A listed volume goes once no unit here is to mount it and no container mounting it runs.
    pub(super) async fn drop_volumes(&mut self, desired: &Desired) {
        let listed: BTreeSet<Uuid> = desired.drop_volumes.iter().copied().collect();
        self.volumes_dropped
            .retain(|volume| listed.contains(volume));
        self.volumes_kept
            .retain(|volume, _| listed.contains(volume));
        if listed.is_empty() {
            return;
        }
        let mounted: BTreeSet<Uuid> = desired
            .units
            .iter()
            .filter(|unit| unit.volume.is_some())
            .map(Unit::volume_id_or_service)
            .collect();
        for id in listed {
            if self.shutdown.is_cancelled() {
                return;
            }
            if mounted.contains(&id) || self.volumes_dropped.contains(&id) {
                continue;
            }
            let volume = volume_name(id);
            let kept = match self.drop_volume(&volume).await {
                Ok(Dropped::Absent) => None,
                Ok(Dropped::Deleted) => {
                    tracing::info!("deleted volume {volume}");
                    None
                }
                Ok(Dropped::Kept(reason)) => Some(reason),
                Err(err) => Some(report(&err)),
            };
            match kept {
                None => {
                    self.volumes_kept.remove(&id);
                    self.volumes_dropped.insert(id);
                }
                Some(reason) => {
                    if self.volumes_kept.get(&id) != Some(&reason) {
                        tracing::warn!("volume {volume} kept for now: {reason}");
                        self.volumes_kept.insert(id, reason);
                    }
                }
            }
        }
    }

    async fn drop_volume(&self, volume: &str) -> Result<Dropped, DockerError> {
        if !self.engine.volume_exists(volume).await? {
            return Ok(Dropped::Absent);
        }
        let containers = self.engine.list_mounting(volume).await?;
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
