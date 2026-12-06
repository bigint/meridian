//! What deploying a unit does to the containers already on the host,
//! decided before anything is touched.

use crate::node::docker::{State, Summary};

use super::spec::SPEC_HASH_LABEL;

/// How many old containers of a unit stay on the host, stopped, for a
/// rollback to find.
const KEEP_OLD: usize = 5;

/// What to do with a unit's containers.
#[derive(Debug, Default)]
pub struct Plan {
    /// The running container already made from the target image and spec,
    /// when there is one: it is kept, and only the proxy is pointed at it.
    pub keep: Option<String>,
    /// A container holding the target's name that can't be kept: stopped,
    /// or from another image or spec. It is renamed out of the way.
    pub rename: Option<Summary>,
    /// Running containers other than the target, oldest first: stopped once
    /// the target serves.
    pub stop: Vec<Summary>,
    /// Stopped containers beyond the newest [`KEEP_OLD`], oldest first.
    pub prune: Vec<Summary>,
}

/// Plans deploying container `name` from image `image_id` with spec hash
/// `hash`, given the unit's `existing` containers.
pub fn plan(name: &str, image_id: &str, hash: &str, mut existing: Vec<Summary>) -> Plan {
    existing.sort_by(|a, b| a.created.cmp(&b.created).then_with(|| a.name.cmp(&b.name)));

    let mut plan = Plan::default();
    let mut stopped = Vec::new();
    for container in existing {
        if container.name == name {
            let same_spec = container
                .labels
                .get(SPEC_HASH_LABEL)
                .is_none_or(|have| have == hash);
            if container.state == State::Running && container.image_id == image_id && same_spec {
                plan.keep = Some(container.id);
                continue;
            }
            plan.rename = Some(container.clone());
        }
        if container.state == State::Running {
            plan.stop.push(container);
        } else {
            stopped.push(container);
        }
    }

    // The newest KEEP_OLD of the stopped and about-to-stop stay; older
    // stopped ones go.
    let mut by_age: Vec<&Summary> = stopped.iter().chain(&plan.stop).collect();
    by_age.sort_by(|a, b| b.created.cmp(&a.created).then_with(|| b.name.cmp(&a.name)));
    let mut prune: Vec<Summary> = by_age
        .into_iter()
        .skip(KEEP_OLD)
        .filter(|container| container.state != State::Running)
        .cloned()
        .collect();
    prune.reverse();
    plan.prune = prune;
    plan
}
