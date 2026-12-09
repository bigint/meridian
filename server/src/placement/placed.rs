use sqlx::PgConnection;
use uuid::Uuid;

use super::Fleet;

#[derive(Clone, Debug, sqlx::FromRow)]
pub(crate) struct Placed {
    pub(crate) id: Uuid,
    /// The deployment that runs, or is going out: the newest deploying, else the newest active.
    pub(crate) current: Option<Uuid>,
    deployed: bool,
    pub(super) volume: Option<String>,
    nodes: Option<Vec<Uuid>>,
    holding: bool,
    pub(super) held_volume: Option<String>,
    held_nodes: Option<Vec<Uuid>>,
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

    pub(super) fn needs_pin(&self, fleet: &Fleet) -> bool {
        self.deployed
            && !fleet.nodes.is_empty()
            && must_move(
                &self.targets(fleet),
                self.volume.is_some(),
                &fleet.dead,
                fleet.alive().next().is_some(),
            )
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
             d.settings ->> 'volume_path' AS volume, d.nodes,
             a.id IS NOT NULL AS holding,
             a.settings ->> 'volume_path' AS held_volume, a.nodes AS held_nodes
           FROM services s LEFT JOIN LATERAL (
             SELECT x.id, x.status, x.settings, x.nodes FROM deployments x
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

#[cfg(test)]
mod tests {
    use std::collections::HashSet;

    use super::*;

    const A: Uuid = Uuid::from_u128(1);
    const B: Uuid = Uuid::from_u128(2);

    fn dead(nodes: &[Uuid]) -> HashSet<Uuid> {
        nodes.iter().copied().collect()
    }

    #[test]
    fn a_service_with_no_node_left_moves() {
        assert!(must_move(&[], false, &dead(&[]), true));
    }

    #[test]
    fn a_service_whose_every_node_is_dead_moves_to_a_live_one() {
        assert!(must_move(&[A, B], false, &dead(&[A, B]), true));
    }

    #[test]
    fn a_service_still_running_on_a_live_node_stays() {
        assert!(!must_move(&[A, B], false, &dead(&[A]), true));
    }

    /// Its data is on the dead node: started elsewhere it would start empty.
    #[test]
    fn a_service_with_a_volume_stays_on_its_dead_node() {
        assert!(!must_move(&[A], true, &dead(&[A]), true));
    }

    #[test]
    fn a_service_stays_when_no_live_node_could_take_it() {
        assert!(!must_move(&[A], false, &dead(&[A]), false));
    }
}
