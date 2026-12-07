use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use meridian_proto::node::{UnitReport, UnitStatus};
use sqlx::PgConnection;

use super::NOT_PLACED;
use crate::desired::{key, service_of};
use crate::placement::Targets;

pub(super) struct Units {
    placed: HashSet<Uuid>,
    reported: HashMap<String, (String, bool)>,
}

impl Units {
    pub(super) async fn load(
        conn: &mut PgConnection,
        server_id: Uuid,
        targets: &Targets,
    ) -> Result<Self, sqlx::Error> {
        // A node holding the active deployment while a newer one deploys elsewhere still runs it.
        let placed = targets
            .on(server_id)
            .into_iter()
            .chain(targets.held_on(server_id))
            .collect();
        let reported = sqlx::query_as::<_, (String, String, bool)>(
            "SELECT unit_key, status, error IS DISTINCT FROM $2
               FROM unit_reports WHERE server_id = $1",
        )
        .bind(server_id)
        .bind(NOT_PLACED)
        .fetch_all(&mut *conn)
        .await?
        .into_iter()
        .map(|(key, status, placed)| (key, (status, placed)))
        .collect();
        Ok(Self { placed, reported })
    }

    /// Any other unit is kept as failed and not placed, so the node removes it and no route leads to it.
    pub(super) async fn status(
        &self,
        conn: &mut PgConnection,
        unit: &UnitReport,
    ) -> Result<Option<(UnitStatus, bool)>, sqlx::Error> {
        let Some(service) = service_of(&unit.key).filter(|id| unit.key == key(*id)) else {
            return Ok(None);
        };
        if self.placed.contains(&service) {
            let of_service = sqlx::query_scalar::<_, bool>(
                "SELECT EXISTS (SELECT 1 FROM deployments WHERE id = $1 AND service_id = $2)",
            )
            .bind(unit.deployment)
            .bind(service)
            .fetch_one(conn)
            .await?;
            return Ok(of_service.then_some((unit.status, true)));
        }
        let removing = self
            .reported
            .get(&unit.key)
            .filter(|(status, _)| status != UnitStatus::Removed.as_str());
        Ok(match (unit.status, removing) {
            (UnitStatus::Removed | UnitStatus::Failed, Some(&(_, placed))) => {
                Some((unit.status, placed))
            }
            (UnitStatus::Removed, None) | (_, Some(_)) => None,
            (_, None) => Some((UnitStatus::Failed, false)),
        })
    }
}
