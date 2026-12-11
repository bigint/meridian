//! One read transaction and a fixed set of queries, so the cells agree however large the fleet.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use super::state::State;
use crate::ingest;
use crate::placement::Targets;
use crate::servers::{Labels, Server};
use crate::store::Presence;

pub const LABELS: [&str; 3] = ["region", "provider", "role"];

#[derive(Debug, thiserror::Error)]
#[error("board: read {what}")]
pub struct FleetError {
    what: &'static str,
    #[source]
    source: sqlx::Error,
}

fn read(what: &'static str) -> impl FnOnce(sqlx::Error) -> FleetError {
    move |source| FleetError { what, source }
}

#[derive(Clone, Debug)]
pub struct App {
    pub id: Uuid,
    pub service: String,
}

#[derive(Clone, Debug)]
pub struct Host {
    pub server: Server,
    pub reporting: bool,
    pub stale: bool,
}

impl Host {
    pub fn new(server: Server, now: OffsetDateTime) -> Self {
        Self {
            reporting: server.last_seen_at.is_some(),
            stale: ingest::stale(&server, now),
            server,
        }
    }

    pub fn id(&self) -> Uuid {
        self.server.id
    }

    pub fn name(&self) -> &str {
        &self.server.name
    }

    /// The region code, or "" until one is set.
    pub fn region(&self) -> &str {
        self.server.region.as_deref().unwrap_or_default()
    }

    pub fn label(&self, key: &str) -> &str {
        self.server.labels.get(key).map_or("", String::as_str)
    }
}

#[derive(Clone, Debug)]
pub struct Cell {
    pub app_id: Uuid,
    pub server_id: Uuid,
    pub state: State,
    // What the server reported, never the deployment's version standing in for it.
    pub versions: Vec<String>,
}

#[derive(Clone, Debug, Default)]
pub struct Filters {
    pub project: Option<Uuid>,
    pub labels: Labels,
    pub server_id: Option<Uuid>,
}

#[derive(Clone, Debug)]
pub struct Board {
    pub apps: HashMap<Uuid, App>,
    pub servers: HashMap<Uuid, Host>,
    pub releases: HashMap<Uuid, String>,
    pub(super) all: Vec<Cell>,
}

impl Board {
    pub async fn load(
        db: &mut PgConnection,
        presence: &Presence,
        targets: &Targets,
        filters: Filters,
        now: OffsetDateTime,
    ) -> Result<Self, FleetError> {
        let (servers, _) = hosts(&mut *db, presence, &filters, now).await?;
        let (apps, assigned) = apps(&mut *db, targets, &filters, &servers).await?;
        let releases = releases(&mut *db, &apps).await?;
        let running = running(&mut *db, &apps, &servers).await?;

        let mut board = Self {
            apps,
            servers,
            releases,
            all: Vec::new(),
        };
        let pairs: BTreeSet<(Uuid, Uuid)> =
            assigned.iter().chain(running.keys()).copied().collect();
        for pair in pairs {
            let containers = running.get(&pair).map_or(&[][..], Vec::as_slice);
            if let Some(cell) = board.cell(pair, assigned.contains(&pair), containers) {
                board.all.push(cell);
            }
        }
        let (apps, servers) = (&board.apps, &board.servers);
        board.all.sort_by_cached_key(|c| {
            let app = apps[&c.app_id].service.clone();
            let server = servers[&c.server_id].name().to_owned();
            (app, server, c.app_id, c.server_id)
        });
        Ok(board)
    }

    fn cell(
        &self,
        (app_id, server_id): (Uuid, Uuid),
        assigned: bool,
        containers: &[String],
    ) -> Option<Cell> {
        let host = self.servers.get(&server_id)?;
        let mut versions = Vec::new();
        for version in containers {
            push_unique(&mut versions, version);
        }
        let release = self.releases.get(&app_id).map_or("", String::as_str);
        let state = State::decide(assigned, &versions, release, host.reporting, host.stale)?;
        Some(Cell {
            app_id,
            server_id,
            state,
            versions,
        })
    }
}

async fn apps(
    db: &mut PgConnection,
    targets: &Targets,
    filters: &Filters,
    servers: &HashMap<Uuid, Host>,
) -> Result<(HashMap<Uuid, App>, HashSet<(Uuid, Uuid)>), FleetError> {
    #[derive(sqlx::FromRow)]
    struct Row {
        id: Uuid,
        project_id: Uuid,
        name: String,
    }
    let services = sqlx::query_as::<_, Row>("SELECT id, project_id, name FROM services")
        .fetch_all(&mut *db)
        .await
        .map_err(read("services"))?;
    let mut apps = HashMap::new();
    for sv in services {
        if filters.project.is_some_and(|id| id != sv.project_id) {
            continue;
        }
        apps.insert(
            sv.id,
            App {
                id: sv.id,
                service: sv.name,
            },
        );
    }
    let assigned = targets
        .pairs()
        .filter(|(app, server)| apps.contains_key(app) && servers.contains_key(server))
        .collect();
    Ok((apps, assigned))
}

async fn releases(
    db: &mut PgConnection,
    apps: &HashMap<Uuid, App>,
) -> Result<HashMap<Uuid, String>, FleetError> {
    Ok(sqlx::query_as::<_, (Uuid, String)>(
        "SELECT DISTINCT ON (d.service_id) d.service_id, d.image FROM deployments d
         WHERE d.status = 'active' ORDER BY d.service_id, d.id DESC",
    )
    .fetch_all(db)
    .await
    .map_err(read("releases"))?
    .into_iter()
    .filter(|(service_id, _)| apps.contains_key(service_id))
    .map(|(service_id, image)| (service_id, image_tag(&image).to_owned()))
    .collect())
}

async fn running(
    db: &mut PgConnection,
    apps: &HashMap<Uuid, App>,
    servers: &HashMap<Uuid, Host>,
) -> Result<HashMap<(Uuid, Uuid), Vec<String>>, FleetError> {
    #[derive(sqlx::FromRow)]
    struct Row {
        service_id: Uuid,
        server_id: Uuid,
        version: Option<String>,
    }
    let placements = sqlx::query_as::<_, Row>(
        "SELECT service_id, server_id, version
           FROM placements WHERE state = 'running' AND service_id IS NOT NULL
           ORDER BY id",
    )
    .fetch_all(db)
    .await
    .map_err(read("placements"))?;
    let mut running: HashMap<(Uuid, Uuid), Vec<String>> = HashMap::new();
    for p in placements {
        if apps.contains_key(&p.service_id) && servers.contains_key(&p.server_id) {
            running
                .entry((p.service_id, p.server_id))
                .or_default()
                .push(p.version.unwrap_or_default());
        }
    }
    Ok(running)
}

pub async fn hosts(
    db: &mut PgConnection,
    presence: &Presence,
    filters: &Filters,
    now: OffsetDateTime,
) -> Result<(HashMap<Uuid, Host>, BTreeMap<String, Vec<String>>), FleetError> {
    let mut every = all_servers(db).await?;
    presence.overlay_all(&mut every);
    let label_values = label_values(&every);
    let servers = every
        .into_iter()
        .filter(|s| filters.server_id.is_none_or(|id| s.id == id))
        .filter(|s| {
            filters
                .labels
                .iter()
                .all(|(key, value)| value.is_empty() || label(s, key) == Some(value))
        })
        .map(|s| (s.id, Host::new(s, now)))
        .collect();
    Ok((servers, label_values))
}

async fn all_servers(db: &mut PgConnection) -> Result<Vec<Server>, FleetError> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, node_index, server_key, private_address,
             proxy_address, memory_free, collect_health, edge, build_concurrency, region, deleted_at
           FROM servers WHERE deleted_at IS NULL ORDER BY name, id",
    )
    .fetch_all(db)
    .await
    .map_err(read("servers"))
}

/// A server's value for a filter: its region is the column, not an agent label.
fn label<'a>(server: &'a Server, key: &str) -> Option<&'a String> {
    match key {
        "region" => server.region.as_ref(),
        _ => server.labels.get(key),
    }
}

fn label_values(servers: &[Server]) -> BTreeMap<String, Vec<String>> {
    LABELS
        .iter()
        .map(|key| {
            let values: BTreeSet<&str> = servers
                .iter()
                .filter_map(|s| label(s, key))
                .map(String::as_str)
                .filter(|v| !v.is_empty())
                .collect();
            (
                (*key).to_owned(),
                values.into_iter().map(str::to_owned).collect(),
            )
        })
        .collect()
}

pub fn image_tag(image: &str) -> &str {
    let name = image.split_once('@').map_or(image, |(name, _)| name);
    match name.rsplit_once(':') {
        Some((_, tag)) if !tag.contains('/') => tag,
        _ => "",
    }
}

fn push_unique(list: &mut Vec<String>, value: &str) {
    if !list.iter().any(|v| v == value) {
        list.push(value.to_owned());
    }
}
