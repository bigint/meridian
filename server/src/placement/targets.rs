use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use sqlx::PgConnection;

use super::Fleet;
use super::placed::{Placed, placed};

#[derive(Clone, Debug)]
pub struct Targets {
    pub fleet: Fleet,
    by_service: HashMap<Uuid, Vec<Uuid>>,
    held: HashMap<Uuid, Vec<Uuid>>,
    with_volume: HashSet<Uuid>,
    moving: HashMap<Uuid, Move>,
}

#[derive(Clone, Debug)]
pub struct Move {
    pub deployment: Uuid,
    pub from: Uuid,
    pub volume: Uuid,
}

impl Targets {
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        Self::read(conn, None).await
    }

    pub async fn of_service(conn: &mut PgConnection, service: Uuid) -> Result<Self, sqlx::Error> {
        Self::read(conn, Some(&[service])).await
    }

    async fn read(conn: &mut PgConnection, only: Option<&[Uuid]>) -> Result<Self, sqlx::Error> {
        let fleet = Fleet::load(&mut *conn).await?;
        let placed = placed(&mut *conn, only).await?;
        Ok(Self::new(fleet, &placed))
    }

    pub(crate) fn new<'a>(fleet: Fleet, placed: impl IntoIterator<Item = &'a Placed>) -> Self {
        let mut with_volume = HashSet::new();
        let mut by_service = HashMap::new();
        let mut held = HashMap::new();
        let mut moving = HashMap::new();
        for s in placed {
            if s.volume.is_some() {
                with_volume.insert(s.id);
            }
            let targets = s.targets(&fleet);
            let on = s.held(&fleet, &targets);
            // Only the same volume moves; a new one starts empty where it lands.
            if let (Some(deployment), Some(&from), Some(volume)) = (s.current, on.first(), s.volume)
                && s.held_volume == Some(volume)
            {
                moving.insert(
                    s.id,
                    Move {
                        deployment,
                        from,
                        volume,
                    },
                );
            }
            if !on.is_empty() {
                held.insert(s.id, on);
            }
            by_service.insert(s.id, targets);
        }
        Self {
            fleet,
            by_service,
            held,
            with_volume,
            moving,
        }
    }

    pub fn of(&self, service: Uuid) -> &[Uuid] {
        self.by_service.get(&service).map_or(&[], Vec::as_slice)
    }

    pub fn has_volume(&self, service: Uuid) -> bool {
        self.with_volume.contains(&service)
    }

    pub fn moving(&self, service: Uuid) -> Option<&Move> {
        self.moving.get(&service)
    }

    pub fn move_of(&self, deployment: Uuid) -> Option<(Uuid, &Move)> {
        self.moving
            .iter()
            .find(|(_, m)| m.deployment == deployment)
            .map(|(service, m)| (*service, m))
    }

    pub fn moving_from(&self, node: Uuid) -> Vec<(Uuid, &Move)> {
        let mut out: Vec<(Uuid, &Move)> = self
            .moving
            .iter()
            .filter(|(_, m)| m.from == node)
            .map(|(service, m)| (*service, m))
            .collect();
        out.sort_unstable_by_key(|(service, _)| *service);
        out
    }

    pub fn runs(&self, service: Uuid, node: Uuid) -> bool {
        self.of(service).contains(&node)
    }

    pub fn holds(&self, service: Uuid, node: Uuid) -> bool {
        self.held
            .get(&service)
            .is_some_and(|nodes| nodes.contains(&node))
    }

    pub fn held_on(&self, node: Uuid) -> Vec<Uuid> {
        let mut out: Vec<Uuid> = self
            .held
            .iter()
            .filter(|(_, nodes)| nodes.contains(&node))
            .map(|(service, _)| *service)
            .collect();
        out.sort_unstable();
        out
    }

    pub fn on(&self, node: Uuid) -> Vec<Uuid> {
        let mut out: Vec<Uuid> = self
            .by_service
            .iter()
            .filter(|(_, nodes)| nodes.contains(&node))
            .map(|(service, _)| *service)
            .collect();
        out.sort_unstable();
        out
    }

    pub fn pairs(&self) -> impl Iterator<Item = (Uuid, Uuid)> + '_ {
        self.by_service
            .iter()
            .flat_map(|(service, nodes)| nodes.iter().map(move |node| (*service, *node)))
    }
}
