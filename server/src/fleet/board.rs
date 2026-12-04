//! The board's data: every app on every server it is placed on or runs on,
//! each a cell with its drift state. It loads with the same fixed set of
//! queries however large the fleet, in one read transaction so the cells
//! agree with each other; filtering, grouping and paging happen in memory
//! (`layout`).

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};

use sqlx::PgConnection;
use time::OffsetDateTime;

use super::state::{State, health_rank, worst};
use crate::ingest;
use crate::servers::{Labels, Server};

/// The one role a service runs as: meridian-node's role name for it.
pub const WEB_ROLE: &str = "web";
/// The server labels the board filters and groups by.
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

/// A service as the board shows it. The board calls its rows apps, as its
/// API does.
#[derive(Clone, Debug)]
pub struct App {
    pub id: i64,
    pub project_id: i64,
    pub project_name: String,
    pub service: String,
}

/// A server as the board shows it: its row, whether its agent has ever
/// reported, and whether it has gone quiet since.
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

    pub fn id(&self) -> i64 {
        self.server.id
    }

    pub fn name(&self) -> &str {
        &self.server.name
    }

    /// One of its labels, or blank.
    pub fn label(&self, key: &str) -> &str {
        self.server.labels.get(key).map_or("", String::as_str)
    }
}

/// One app on one server. Its state is the worst of its roles': each role
/// the service is placed with here, and each role running here that it
/// isn't placed with, has its own.
#[derive(Clone, Debug)]
pub struct Cell {
    pub app_id: i64,
    pub server_id: i64,
    pub state: State,
    /// What the server reported running, never the deployment's version
    /// standing in for it. A container without a version counts as blank.
    pub versions: Vec<String>,
    /// The worst health among its containers; blank when none said.
    pub health: String,
    /// The release's version; blank when there is none.
    pub release: String,
    pub role_states: BTreeMap<String, State>,
}

impl Cell {
    /// The first version running, or blank.
    pub fn version(&self) -> &str {
        self.versions
            .iter()
            .find(|v| !v.is_empty())
            .map_or("", String::as_str)
    }
}

/// A project, for the filters.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Project {
    pub id: i64,
    pub name: String,
}

/// What the board, the map and the server pages narrow it by. Blank strings
/// and `None` are no filter.
#[derive(Clone, Debug, Default)]
pub struct Filters {
    pub project: Option<i64>,
    /// Part of a service's name, any case.
    pub app_query: String,
    /// A service's whole name.
    pub service: String,
    pub state: String,
    /// A label to group by, "none", or blank for automatic.
    pub group: String,
    /// "apps" or "servers".
    pub view: String,
    pub page: i64,
    /// Server labels by key (region, provider, role).
    pub labels: Labels,
    pub app_id: Option<i64>,
    pub server_id: Option<i64>,
}

/// The apps × servers grid and everything around it.
#[derive(Clone, Debug)]
pub struct Board {
    pub filters: Filters,
    pub apps: HashMap<i64, App>,
    pub servers: HashMap<i64, Host>,
    /// The version of each app's newest active deployment.
    pub releases: HashMap<i64, String>,
    pub projects: Vec<Project>,
    /// Apps with a deploy going out: queued, building or deploying.
    pub deploying: HashSet<i64>,
    /// The values each label in [`LABELS`] takes across the whole fleet,
    /// whatever the filters.
    pub label_values: BTreeMap<String, Vec<String>>,
    pub(super) all: Vec<Cell>,
}

/// One container running a service on a server.
struct Container {
    role: String,
    version: String,
    health: String,
}

impl Board {
    /// Reads the board. Pass a read transaction, so every query sees the
    /// same moment.
    pub async fn load(
        db: &mut PgConnection,
        filters: Filters,
        now: OffsetDateTime,
    ) -> Result<Self, FleetError> {
        let every = all_servers(&mut *db).await?;
        let label_values = label_values(&every);
        let servers: HashMap<i64, Host> = every
            .into_iter()
            .filter(|s| filters.server_id.is_none_or(|id| s.id == id))
            .filter(|s| {
                filters
                    .labels
                    .iter()
                    .all(|(key, value)| value.is_empty() || s.labels.get(key) == Some(value))
            })
            .map(|s| (s.id, Host::new(s, now)))
            .collect();
        let (apps, assigned) = apps(&mut *db, &filters, &servers).await?;
        let releases = releases(&mut *db, &apps).await?;
        let projects =
            sqlx::query_as::<_, Project>("SELECT id, name FROM projects ORDER BY name, id")
                .fetch_all(&mut *db)
                .await
                .map_err(read("projects"))?;
        let deploying = sqlx::query_scalar::<_, i64>(
            "SELECT DISTINCT service_id FROM deployments
             WHERE status IN ('queued', 'building', 'deploying')",
        )
        .fetch_all(&mut *db)
        .await
        .map_err(read("deployments"))?
        .into_iter()
        .collect();
        let running = running(&mut *db, &apps, &servers).await?;

        let mut board = Self {
            filters,
            apps,
            servers,
            releases,
            projects,
            deploying,
            label_values,
            all: Vec::new(),
        };
        let pairs: BTreeSet<(i64, i64)> = assigned.iter().chain(running.keys()).copied().collect();
        for pair in pairs {
            let containers = running.get(&pair).map_or(&[][..], Vec::as_slice);
            if let Some(cell) = board.cell(pair, assigned.contains(&pair), containers) {
                board.all.push(cell);
            }
        }
        Ok(board)
    }

    /// The cell of `app` on `server`, or `None` when it has no state to
    /// show.
    fn cell(
        &self,
        (app_id, server_id): (i64, i64),
        assigned: bool,
        containers: &[Container],
    ) -> Option<Cell> {
        let host = self.servers.get(&server_id)?;
        let mut roles: Vec<&str> = if assigned { vec![WEB_ROLE] } else { vec![] };
        let mut by_role: HashMap<&str, Vec<String>> = HashMap::new();
        let mut versions = Vec::new();
        let mut health: Option<(&str, usize)> = None;
        for c in containers {
            if !roles.contains(&c.role.as_str()) {
                roles.push(&c.role);
            }
            push_unique(by_role.entry(&c.role).or_default(), &c.version);
            push_unique(&mut versions, &c.version);
            if !c.health.is_empty() {
                let rank = health_rank(&c.health);
                if health.is_none_or(|(_, worst)| rank < worst) {
                    health = Some((&c.health, rank));
                }
            }
        }
        let release = self.releases.get(&app_id).cloned().unwrap_or_default();
        let role_states: BTreeMap<String, State> = roles
            .into_iter()
            .filter_map(|role| {
                let ran = by_role.get(role).map_or(&[][..], Vec::as_slice);
                State::decide(
                    assigned && role == WEB_ROLE,
                    ran,
                    &release,
                    host.reporting,
                    host.stale,
                )
                .map(|state| (role.to_owned(), state))
            })
            .collect();
        let state = worst(role_states.values().copied())?;
        Some(Cell {
            app_id,
            server_id,
            state,
            versions,
            health: health.map_or_default(|(h, _)| h.to_owned()),
            release,
            role_states,
        })
    }
}

/// The services the filters keep, as apps, and the (app, server) pairs
/// Meridian placed among the board's servers.
async fn apps(
    db: &mut PgConnection,
    filters: &Filters,
    servers: &HashMap<i64, Host>,
) -> Result<(HashMap<i64, App>, HashSet<(i64, i64)>), FleetError> {
    #[derive(sqlx::FromRow)]
    struct Row {
        id: i64,
        project_id: i64,
        name: String,
        server_id: Option<i64>,
        project_name: String,
    }
    let services = sqlx::query_as::<_, Row>(
        "SELECT services.id, services.project_id, services.name, services.server_id,
           projects.name AS project_name
         FROM services JOIN projects ON projects.id = services.project_id
         ORDER BY projects.name, services.name, services.id",
    )
    .fetch_all(db)
    .await
    .map_err(read("services"))?;
    let query = filters.app_query.to_lowercase();
    let mut apps = HashMap::new();
    let mut assigned = HashSet::new();
    for sv in services {
        if filters.app_id.is_some_and(|id| id != sv.id)
            || filters.project.is_some_and(|id| id != sv.project_id)
            || (!filters.service.is_empty() && sv.name != filters.service)
            || (!query.is_empty() && !sv.name.to_lowercase().contains(&query))
        {
            continue;
        }
        if let Some(server) = sv.server_id.filter(|id| servers.contains_key(id)) {
            assigned.insert((sv.id, server));
        }
        apps.insert(
            sv.id,
            App {
                id: sv.id,
                project_id: sv.project_id,
                project_name: sv.project_name,
                service: sv.name,
            },
        );
    }
    Ok((apps, assigned))
}

/// Each app's release: the tag of its newest active deployment's image.
async fn releases(
    db: &mut PgConnection,
    apps: &HashMap<i64, App>,
) -> Result<HashMap<i64, String>, FleetError> {
    Ok(sqlx::query_as::<_, (i64, String)>(
        "SELECT d.service_id, d.image FROM deployments d
         WHERE d.status = 'active' AND d.id = (
           SELECT MAX(x.id) FROM deployments x
           WHERE x.service_id = d.service_id AND x.status = 'active')",
    )
    .fetch_all(db)
    .await
    .map_err(read("releases"))?
    .into_iter()
    .filter(|(service_id, _)| apps.contains_key(service_id))
    .map(|(service_id, image)| (service_id, image_tag(&image).to_owned()))
    .collect())
}

/// The containers running each app on each server, as agents last reported.
async fn running(
    db: &mut PgConnection,
    apps: &HashMap<i64, App>,
    servers: &HashMap<i64, Host>,
) -> Result<HashMap<(i64, i64), Vec<Container>>, FleetError> {
    #[derive(sqlx::FromRow)]
    struct Row {
        service_id: i64,
        server_id: i64,
        role: Option<String>,
        version: Option<String>,
        health: Option<String>,
    }
    let placements = sqlx::query_as::<_, Row>(
        "SELECT service_id, server_id, role, version, health
           FROM placements WHERE state = 'running' AND service_id IS NOT NULL
           ORDER BY id",
    )
    .fetch_all(db)
    .await
    .map_err(read("placements"))?;
    let mut running: HashMap<(i64, i64), Vec<Container>> = HashMap::new();
    for p in placements {
        if apps.contains_key(&p.service_id) && servers.contains_key(&p.server_id) {
            running
                .entry((p.service_id, p.server_id))
                .or_default()
                .push(Container {
                    role: p.role.unwrap_or_default(),
                    version: p.version.unwrap_or_default(),
                    health: p.health.unwrap_or_default(),
                });
        }
    }
    Ok(running)
}

/// Every server, deleted ones too, by name.
async fn all_servers(db: &mut PgConnection) -> Result<Vec<Server>, FleetError> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at,
             roles, public_ip, mesh_index, node_index,
             wg_public_key, proxy_address, memory_free, collect_health,
             collect_reported_at, deleted_at, created_at, updated_at
           FROM servers ORDER BY name, id",
    )
    .fetch_all(db)
    .await
    .map_err(read("servers"))
}

/// The values each filter label takes across `servers`, sorted; every label
/// is present, with no values when no server has it.
fn label_values(servers: &[Server]) -> BTreeMap<String, Vec<String>> {
    LABELS
        .iter()
        .map(|key| {
            let values: BTreeSet<&str> = servers
                .iter()
                .filter_map(|s| s.labels.get(*key))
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

/// The tag of an image reference: "d42" for
/// "10.210.0.2:5000/1-2:d42@sha256:…", blank when it has none.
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
