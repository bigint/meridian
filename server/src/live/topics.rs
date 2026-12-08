//! What a page shows, named so a change refreshes only the pages that show it. Every signed-in
//! user sees every project, so any session may take any topic.

use std::fmt;

use uuid::Uuid;

use crate::world::World;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub enum Topic {
    /// The list of projects and what each shows of its services.
    Projects,
    /// The servers, the board and the map.
    Fleet,
    /// Integrations and join tokens.
    Settings,
    Project(Uuid),
    Service(Uuid),
    Server(Uuid),
    Deployment(Uuid),
}

impl Topic {
    pub fn parse(text: &str) -> Option<Self> {
        match text.split_once(':') {
            None => match text {
                "projects" => Some(Self::Projects),
                "fleet" => Some(Self::Fleet),
                "settings" => Some(Self::Settings),
                _ => None,
            },
            Some((kind, id)) => {
                let id = id.parse::<Uuid>().ok()?;
                match kind {
                    "project" => Some(Self::Project(id)),
                    "service" => Some(Self::Service(id)),
                    "server" => Some(Self::Server(id)),
                    "deployment" => Some(Self::Deployment(id)),
                    _ => None,
                }
            }
        }
    }

    /// A service's own topic, its project's and the list's.
    pub fn service(world: &World, id: Uuid) -> Vec<Self> {
        let mut topics = vec![Self::Service(id), Self::Projects];
        if let Some(project) = world.service(id).map(|svc| svc.named.project_id) {
            topics.push(Self::Project(project));
        }
        topics
    }

    /// A server's own topic, the fleet's, and those of the services it runs.
    pub fn server(world: &World, id: Uuid) -> Vec<Self> {
        let mut topics = vec![Self::Server(id), Self::Fleet];
        for service in world.targets.on(id) {
            topics.extend(Self::service(world, service));
        }
        topics
    }

    /// A deployment's topic and its service's.
    pub fn deployment(world: &World, id: Uuid, service: Uuid) -> Vec<Self> {
        let mut topics = Self::service(world, service);
        topics.push(Self::Deployment(id));
        topics
    }
}

impl fmt::Display for Topic {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Projects => f.write_str("projects"),
            Self::Fleet => f.write_str("fleet"),
            Self::Settings => f.write_str("settings"),
            Self::Project(id) => write!(f, "project:{id}"),
            Self::Service(id) => write!(f, "service:{id}"),
            Self::Server(id) => write!(f, "server:{id}"),
            Self::Deployment(id) => write!(f, "deployment:{id}"),
        }
    }
}
