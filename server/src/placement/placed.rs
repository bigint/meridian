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
        self.deployed && self.targets(fleet).is_empty() && !fleet.nodes.is_empty()
    }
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
