use sqlx::PgConnection;
use sqlx::types::Json;
use uuid::Uuid;

use super::Fleet;
use super::regions::{Want, choose, default_want};
use crate::servers::Server;

#[derive(Clone, Debug, sqlx::FromRow)]
pub(crate) struct Placed {
    pub(crate) id: Uuid,
    /// The deployment that runs, or is going out: the newest deploying, else the newest active.
    pub(crate) current: Option<Uuid>,
    deployed: bool,
    /// The id of the volume it mounts, if any.
    pub(super) volume: Option<Uuid>,
    nodes: Option<Vec<Uuid>>,
    holding: bool,
    pub(super) held_volume: Option<Uuid>,
    held_nodes: Option<Vec<Uuid>>,
    /// The regions of the deployment going out, when it was made with new ones.
    regions: Option<Json<Vec<Want>>>,
}

/// What a placement pass changes for a service.
pub(super) enum Plan {
    /// It runs on these servers, with these regions stored first when given.
    Move {
        wants: Option<Vec<Want>>,
        to: Vec<Uuid>,
    },
    /// Its volume's server is now in another region: the service asks for that one, and stays.
    Keep(Want),
    /// It must be placed, but no server in its regions can take it.
    Stuck,
}

impl Placed {
    pub(super) fn targets(&self, fleet: &Fleet) -> Vec<Uuid> {
        if !self.deployed {
            return Vec::new();
        }
        fleet.targets(self.id, self.nodes.as_deref(), self.volume.is_some())
    }

    pub(super) fn held(&self, fleet: &Fleet, targets: &[Uuid]) -> Vec<Uuid> {
        if !self.holding {
            return Vec::new();
        }
        let mut held = fleet.targets(
            self.id,
            self.held_nodes.as_deref(),
            self.held_volume.is_some(),
        );
        held.retain(|id| !targets.contains(id));
        held
    }

    /// The regions it runs in: those of the deployment going out, else the service's.
    fn wants<'a>(&'a self, fleet: &'a Fleet) -> &'a [Want] {
        self.regions
            .as_ref()
            .map_or_else(|| fleet.wants(self.id), |r| r.0.as_slice())
    }

    pub(super) fn needs_pin(&self, fleet: &Fleet) -> bool {
        matches!(self.plan(fleet), Some(Plan::Move { .. } | Plan::Keep(_)))
    }

    /// What a placement pass changes for it, if anything. A copy with a volume never moves off its
    /// server here, dead or not; only a deploy moves its data. One with no regions yet keeps the old
    /// rule, so it stays until it has no node left or every node it has is dead.
    pub(super) fn plan(&self, fleet: &Fleet) -> Option<Plan> {
        if !self.deployed || fleet.nodes.is_empty() {
            return None;
        }
        let targets = self.targets(fleet);
        let with_volume = self.volume.is_some();
        if with_volume && let Some(&on) = targets.first() {
            let region = fleet.node(on).and_then(Server::region)?;
            let want = Want {
                region: region.to_owned(),
                count: 1,
            };
            return (fleet.wants(self.id) != std::slice::from_ref(&want))
                .then_some(Plan::Keep(want));
        }
        let wants = self.wants(fleet);
        if wants.is_empty() {
            let any_alive = fleet.alive().next().is_some();
            if !must_move(&targets, with_volume, &fleet.dead, any_alive) {
                return None;
            }
            if targets.is_empty() {
                // Never placed: one copy in the region with the most servers.
                let Some(want) = default_want(fleet) else {
                    return Some(Plan::Stuck);
                };
                let to = choose(fleet, std::slice::from_ref(&want), &targets, with_volume);
                if to.is_empty() {
                    return Some(Plan::Stuck);
                }
                return Some(Plan::Move {
                    wants: Some(vec![want]),
                    to,
                });
            }
            // Placed before regions: the best node anywhere, as before, and its region from then
            // on. max_by_key keeps the last of equals, so walk from the highest id down.
            let best = fleet.nodes.iter().rev().max_by_key(|n| {
                (
                    !fleet.dead.contains(&n.id),
                    !fleet.stale.contains(&n.id),
                    n.memory_free.unwrap_or(0),
                )
            })?;
            let to = vec![best.id];
            if to == targets {
                return None;
            }
            let wants = best.region().map(|region| {
                vec![Want {
                    region: region.to_owned(),
                    count: 1,
                }]
            });
            return Some(Plan::Move { wants, to });
        }
        let to = choose(fleet, wants, &targets, with_volume);
        // With no live server in its regions to move to, its copies stay where they are.
        if to.is_empty() {
            return targets.is_empty().then_some(Plan::Stuck);
        }
        (to != targets).then_some(Plan::Move { wants: None, to })
    }
}

/// Whether a deployed service must be pinned again: it has no node left, or every node it has is
/// dead and a live one could take it. One with a volume stays, as its data is on the dead node.
fn must_move(
    targets: &[Uuid],
    with_volume: bool,
    dead: &std::collections::HashSet<Uuid>,
    any_alive: bool,
) -> bool {
    targets.is_empty()
        || (!with_volume && any_alive && targets.iter().all(|node| dead.contains(node)))
}

pub(crate) async fn placed(
    conn: &mut PgConnection,
    only: Option<&[Uuid]>,
) -> Result<Vec<Placed>, sqlx::Error> {
    sqlx::query_as::<_, Placed>(
        "SELECT s.id, d.id AS current, d.id IS NOT NULL AS deployed,
             (d.settings ->> 'volume_id')::uuid AS volume, d.nodes,
             a.id IS NOT NULL AS holding,
             (a.settings ->> 'volume_id')::uuid AS held_volume,
             a.nodes AS held_nodes,
             CASE WHEN d.status = 'deploying' THEN d.regions END AS regions
           FROM services s LEFT JOIN LATERAL (
             SELECT x.id, x.status, x.settings, x.nodes, x.regions FROM deployments x
             WHERE x.service_id = s.id AND x.status IN ('deploying', 'active')
             ORDER BY CASE x.status WHEN 'deploying' THEN 0 ELSE 1 END, x.id DESC LIMIT 1
           ) d ON true LEFT JOIN LATERAL (
             SELECT x.id, x.settings, x.nodes FROM deployments x
             WHERE x.service_id = s.id AND x.status = 'active' AND d.status = 'deploying'
             ORDER BY x.id DESC LIMIT 1
           ) a ON true
           WHERE ($1::uuid[] IS NULL OR s.id = ANY($1)) ORDER BY s.id",
    )
    .bind(only)
    .fetch_all(conn)
    .await
}
