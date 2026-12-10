use std::time::Duration;

use meridian_proto::node::{Desired, VolumeSize, volume_name};
use meridian_proto::runtime::report;
use tokio::time::Instant;

use super::reconcile::Node;

const MEASURE_EVERY: Duration = Duration::from_mins(5);

impl Node {
    /// Every few minutes, and at once when a unit with a volume changed, so a new one shows soon.
    pub(super) async fn measure_volumes(&mut self, desired: &Desired) {
        let units: Vec<(String, String, String)> = desired
            .units
            .iter()
            .filter(|unit| unit.volume.is_some())
            .filter(|unit| self.state.units.contains_key(&unit.key))
            .map(|unit| {
                (
                    unit.key.clone(),
                    unit.fingerprint.clone(),
                    volume_name(unit.volume_id_or_service()),
                )
            })
            .collect();
        let seen: Vec<(String, String)> = units
            .iter()
            .map(|(key, fingerprint, _)| (key.clone(), fingerprint.clone()))
            .collect();
        let due = self
            .volumes_measured
            .as_ref()
            .is_none_or(|(at, before)| at.elapsed() >= MEASURE_EVERY || *before != seen);
        if !due {
            return;
        }
        self.volumes_measured = Some((Instant::now(), seen));
        if units.is_empty() {
            return;
        }
        let sizes = match self.engine.volume_sizes().await {
            Ok(sizes) => sizes,
            Err(err) => {
                tracing::warn!("measure volumes: {}", report(&err));
                return;
            }
        };
        self.volume_sizes = units
            .into_iter()
            .filter_map(|(key, _, volume)| {
                Some(VolumeSize {
                    key,
                    bytes: *sizes.get(&volume)?,
                })
            })
            .collect();
    }
}
