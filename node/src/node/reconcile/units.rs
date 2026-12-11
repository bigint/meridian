use std::collections::{BTreeSet, HashMap};
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{Desired, MAX_ERROR_BYTES, Unit, UnitStatus};
use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::{Node, PassError};
use crate::docker::{State as ContainerState, Summary};
use crate::meridian::cut;
use crate::node::deploy::Target;
use crate::node::revive;
use crate::node::state::{Outcome, UnitRecord};

const RETRY_AFTER: Duration = Duration::from_secs(60);

impl Node {
    // A new server id means this one was deleted and rejoined: apply and report everything again.
    pub(super) fn joined_as(&mut self, server: Uuid) {
        if self.state.server.is_some_and(|was| was != server) {
            tracing::info!("joined again as server {server}: reporting every unit afresh");
            for record in self.state.units.values_mut() {
                record.fingerprint.clear();
            }
            self.state.proxy_sent = false;
        }
        self.state.server = Some(server);
    }

    // Also gives the units whose service runs another version, which `due` deploys again.
    pub(super) async fn revive(&self, units: &[Unit]) -> BTreeSet<String> {
        // A service moving off this node stays stopped.
        let apps: BTreeSet<&str> = self
            .state
            .units
            .values()
            .filter(|record| !self.state.exporting.contains_key(&record.service))
            .map(|record| record.app.as_str())
            .collect();
        if apps.is_empty() && units.is_empty() {
            return BTreeSet::new();
        }
        let containers = match self
            .engine
            .list_labelled(meridian_proto::container::APP_LABEL)
            .await
        {
            Ok(containers) => containers,
            Err(err) => {
                tracing::warn!("look at the units' containers: {}", report(&err));
                return BTreeSet::new();
            }
        };
        revive::revive(&self.engine, &apps, &containers).await;
        off_version(units, &containers)
    }

    pub(super) fn due(&self, unit: &Unit, off_version: &BTreeSet<String>) -> bool {
        if self.restore_due(unit) && self.state.units.get(&unit.key).is_none_or(retry_due) {
            return true;
        }
        match self.state.units.get(&unit.key) {
            Some(record) if record.fingerprint == unit.fingerprint => match record.outcome {
                Outcome::Failed { .. } => retry_due(record),
                Outcome::Succeeded => {
                    let off = off_version.contains(&unit.key);
                    if off {
                        tracing::info!(
                            unit = %unit.key,
                            "runs another version than its deployment's: deploying it again"
                        );
                    }
                    off
                }
            },
            _ => true,
        }
    }

    // Else Meridian waits on this node until the deployment times out, with nothing to show why.
    pub async fn fail_waiting(&mut self, desired: &Desired, err: &PassError) {
        let error = format!("the server couldn't apply it: {}", report(err));
        let error = cut(&error, MAX_ERROR_BYTES).to_owned();
        let at = OffsetDateTime::now_utc();
        let off_version = BTreeSet::new();
        for unit in &desired.units {
            if !self.due(unit, &off_version) {
                continue;
            }
            // Nothing of the unit was touched: what served it, and its image, stay.
            let previous = self.state.units.get(&unit.key);
            let address = previous.and_then(|record| record.address.clone());
            let image = previous.and_then(|record| record.image.clone());
            self.record(
                &unit.key,
                unit.deployment,
                UnitStatus::Failed,
                Some(&error),
                address.as_deref(),
            );
            self.state.units.insert(
                unit.key.clone(),
                UnitRecord {
                    service: unit.service,
                    deployment: unit.deployment,
                    app: Target::new(unit).app,
                    fingerprint: unit.fingerprint.clone(),
                    outcome: Outcome::Failed { at },
                    error: Some(error.clone()),
                    address,
                    image,
                },
            );
        }
        if let Err(err) = self.flush().await {
            tracing::warn!("{}", report(&err));
        }
    }

    pub(super) async fn remove_unwanted(
        &mut self,
        desired: &Desired,
        units: &[&Unit],
        fresh: bool,
    ) -> Result<(), PassError> {
        let wanted: BTreeSet<&str> = units.iter().map(|unit| unit.key.as_str()).collect();
        let wanted_services: BTreeSet<Uuid> = units.iter().map(|unit| unit.service).collect();
        let removes: BTreeSet<&str> = desired.remove.iter().map(String::as_str).collect();
        for key in removes {
            if wanted.contains(key) {
                continue;
            }
            let record = match self.state.units.get(key) {
                Some(record) => retry_due(record).then(|| record.clone()),
                // Only on a fresh state: each lookup costs a Docker call.
                None if fresh => self.orphan(key, &wanted_services).await,
                None => None,
            };
            let Some(record) = record else {
                continue;
            };
            self.remove(key, record).await?;
        }
        Ok(())
    }

    // Meridian waits for a removal report even when this node has no record, such as after lost state.
    async fn orphan(&self, key: &str, wanted: &BTreeSet<Uuid>) -> Option<UnitRecord> {
        let (app, _replica) = key.rsplit_once('-')?;
        let service = meridian_proto::container::service_of_app(app)
            .filter(|service| !wanted.contains(service))?;
        let containers = match self
            .engine
            .list(&[(meridian_proto::container::APP_LABEL, app)])
            .await
        {
            Ok(containers) => containers,
            Err(err) => {
                tracing::warn!(unit = %key, "look for its containers: {}", report(&err));
                return None;
            }
        };
        let newest = containers.iter().max_by_key(|c| c.created);
        let deployment = newest
            .and_then(|c| c.labels.get(meridian_proto::container::DEPLOYMENT_ID_LABEL))
            .and_then(|id| id.parse().ok())
            .unwrap_or_default();
        if newest.is_some() {
            tracing::info!(unit = %key, "not in the state, but its containers are on the host");
        } else {
            tracing::info!(unit = %key, "not in the state, and none of its containers are on the host");
        }
        Some(UnitRecord {
            service,
            deployment,
            app: app.to_owned(),
            fingerprint: String::new(),
            outcome: Outcome::Succeeded,
            error: None,
            address: None,
            image: None,
        })
    }
}

fn off_version(units: &[Unit], containers: &[Summary]) -> BTreeSet<String> {
    use meridian_proto::container::{APP_LABEL, VERSION_LABEL};
    let mut running: HashMap<&str, Vec<&str>> = HashMap::new();
    for container in containers {
        if container.state != ContainerState::Running {
            continue;
        }
        let Some(app) = container.labels.get(APP_LABEL) else {
            continue;
        };
        let version = container
            .labels
            .get(VERSION_LABEL)
            .map_or("", String::as_str);
        running.entry(app).or_default().push(version);
    }
    units
        .iter()
        .filter(|unit| {
            let target = Target::new(unit);
            running
                .get(target.app.as_str())
                .is_some_and(|versions| versions.iter().any(|v| *v != target.version))
        })
        .map(|unit| unit.key.clone())
        .collect()
}

fn retry_due(record: &UnitRecord) -> bool {
    match record.outcome {
        Outcome::Succeeded => true,
        Outcome::Failed { at } => OffsetDateTime::now_utc() >= at + RETRY_AFTER,
    }
}
