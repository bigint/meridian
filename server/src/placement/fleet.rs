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
        let mut named: HashMap<Uuid, HashSet<Uuid>> = HashMap::new();
        let rows =
            sqlx::query_as::<_, (Uuid, Uuid)>("SELECT service_id, server_id FROM service_nodes")
                .fetch_all(&mut *conn)
                .await?;
        for (service, server) in rows {
            named.entry(service).or_default().insert(server);
        }
        Ok(Self { nodes, named })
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
