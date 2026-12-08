use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use sqlx::PgConnection;

use crate::servers::{self, Server};

#[derive(Clone, Debug)]
pub struct Fleet {
    pub nodes: Vec<Server>,
    named: HashMap<Uuid, HashSet<Uuid>>,
}

impl Fleet {
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        let nodes = servers::live_nodes(&mut *conn).await?;
        let pins = pins(&mut *conn, None).await?;
        Ok(Self::new(nodes, pins))
    }

    /// The nodes in id order, and the (service, node) pins.
    pub fn new(nodes: Vec<Server>, pins: impl IntoIterator<Item = (Uuid, Uuid)>) -> Self {
        let mut named: HashMap<Uuid, HashSet<Uuid>> = HashMap::new();
        for (service, server) in pins {
            named.entry(service).or_default().insert(server);
        }
        Self { nodes, named }
    }

    pub fn node(&self, id: Uuid) -> Option<&Server> {
        self.nodes.iter().find(|n| n.id == id)
    }

    pub fn targets(&self, service: Uuid, nodes: Option<&[Uuid]>, with_volume: bool) -> Vec<Uuid> {
        let live = |named: &dyn Fn(Uuid) -> bool| -> Vec<Uuid> {
            self.nodes
                .iter()
                .map(|n| n.id)
                .filter(|id| named(*id))
                .collect()
        };
        let mut out = nodes.map_or_else(Vec::new, |nodes| live(&|id| nodes.contains(&id)));
        if out.is_empty()
            && let Some(named) = self.named.get(&service)
        {
            out = live(&|id| named.contains(&id));
        }
        if with_volume {
            out.truncate(1);
        }
        out
    }

    pub(super) fn live_ids(&self) -> Vec<Uuid> {
        self.nodes.iter().map(|n| n.id).collect()
    }
}

/// (service, node) for the services given, or for all.
pub(crate) async fn pins(
    conn: &mut PgConnection,
    only: Option<&[Uuid]>,
) -> Result<Vec<(Uuid, Uuid)>, sqlx::Error> {
    sqlx::query_as::<_, (Uuid, Uuid)>(
        "SELECT service_id, server_id FROM service_nodes
           WHERE ($1::uuid[] IS NULL OR service_id = ANY($1))",
    )
    .bind(only)
    .fetch_all(conn)
    .await
}
