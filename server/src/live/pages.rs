//! The logs and traffic pages' JSON: the containers a page merges, each
//! with a label and a tone, the names the proxy's request lines can be read
//! with, and the grant the page's `/live` stream opens with. The endpoints
//! (`api::logs`) answer with these.

use std::collections::{BTreeMap, HashMap, HashSet};
use uuid::Uuid;

use meridian_proto::agent::snapshot::ContainerKind;
use sqlx::PgPool;

use super::traffic::FLEET;
use super::{Hub, placements_limit};
use crate::api::model::{
    LogPlacement, LogSource, LogStream, LogView, NamedRef, StringMap, short_id,
};
use crate::servers::short_name;

/// How many tones tell merged containers apart.
const TONES: usize = 8;

#[derive(Debug, thiserror::Error)]
#[error("live pages")]
pub struct PagesError(#[from] sqlx::Error);

/// A container as the logs pages need it.
#[derive(Debug, sqlx::FromRow)]
struct Row {
    id: Uuid,
    server_id: Uuid,
    container_id: String,
    name: String,
    #[sqlx(try_from = "String")]
    kind: ContainerKind,
    state: Option<String>,
    deployment_id: Option<Uuid>,
    service_id: Option<Uuid>,
    /// The name of the service it runs, if any.
    service_name: Option<String>,
    server_name: String,
    /// How many containers the query found before its limit.
    total: i64,
}

impl Hub {
    /// `GET /api/services/{id}/logs`: the service's current containers,
    /// running ones first, the first [`super::MAX_PLACEMENTS`]. `None` for no such
    /// service.
    pub async fn service_logs(
        &self,
        user: Uuid,
        service: Uuid,
    ) -> Result<Option<LogView>, PagesError> {
        let db = self.store().read();
        let Some(named) =
            sqlx::query_as::<_, NamedRef>("SELECT id, name FROM services WHERE id = $1")
                .bind(service)
                .fetch_optional(db)
                .await?
        else {
            return Ok(None);
        };
        let rows = service_rows(db, service).await?;
        let mut view = self.logs_view(user, &rows).await?;
        view.service = Some(named);
        Ok(Some(view))
    }

    /// `GET /api/placements/{id}/logs`: one container. `None` for no such
    /// placement.
    pub async fn placement_logs(
        &self,
        user: Uuid,
        placement: Uuid,
    ) -> Result<Option<LogView>, PagesError> {
        let db = self.store().read();
        let Some(row) = sqlx::query_as::<_, Row>(
            "SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
                 p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
                 COUNT(*) OVER () AS total
               FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id WHERE p.id = $1",
        )
        .bind(placement)
        .fetch_optional(db)
        .await?
        else {
            return Ok(None);
        };
        let service = match row.service_id {
            Some(id) => {
                sqlx::query_as::<_, NamedRef>("SELECT id, name FROM services WHERE id = $1")
                    .bind(id)
                    .fetch_optional(db)
                    .await?
            }
            None => None,
        };
        let placement = LogPlacement {
            id: row.id,
            deployment_id: row.deployment_id,
            name: row.name.clone(),
            running: row.state.as_deref() == Some("running"),
            state: row.state.clone(),
            server: NamedRef {
                id: row.server_id,
                name: row.server_name.clone(),
            },
            service,
        };
        let mut view = self.logs_view(user, std::slice::from_ref(&row)).await?;
        view.placement = Some(placement);
        Ok(Some(view))
    }

    /// `GET /api/projects/{id}/logs`: the running containers of the
    /// project's services, at most [`super::MAX_PLACEMENTS`]. Every service
    /// gets one before any gets a second, so a project with more containers
    /// than that still hears from each service. `None` for no such project.
    pub async fn project_logs(
        &self,
        user: Uuid,
        project: Uuid,
    ) -> Result<Option<LogView>, PagesError> {
        let Some(rows) = project_rows(self.store().read(), project).await? else {
            return Ok(None);
        };
        Ok(Some(self.logs_view(user, &rows).await?))
    }

    /// `GET /api/services/{id}/logs/containers`: the ids of the containers
    /// [`Self::service_logs`] would stream now. `None` for no such service.
    pub async fn service_log_containers(
        &self,
        service: Uuid,
    ) -> Result<Option<Vec<Uuid>>, PagesError> {
        let db = self.store().read();
        if sqlx::query_scalar::<_, Uuid>("SELECT id FROM services WHERE id = $1")
            .bind(service)
            .fetch_optional(db)
            .await?
            .is_none()
        {
            return Ok(None);
        }
        let rows = service_rows(db, service).await?;
        Ok(Some(rows.iter().map(|r| r.id).collect()))
    }

    /// `GET /api/projects/{id}/logs/containers`: the ids of the containers
    /// [`Self::project_logs`] would stream now. `None` for no such project.
    pub async fn project_log_containers(
        &self,
        project: Uuid,
    ) -> Result<Option<Vec<Uuid>>, PagesError> {
        let rows = project_rows(self.store().read(), project).await?;
        Ok(rows.map(|rows| rows.iter().map(|r| r.id).collect()))
    }

    /// `GET /api/traffic`: the proxy on every server, the first
    /// [`super::MAX_PLACEMENTS`] by server.
    pub async fn fleet_traffic(&self, user: Uuid) -> Result<LogView, PagesError> {
        let db = self.store().read();
        let rows = sqlx::query_as::<_, Row>(
            "SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
                 p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
                 COUNT(*) OVER () AS total
               FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id
               WHERE p.kind = 'proxy' ORDER BY p.server_id, p.id LIMIT $1",
        )
        .bind(placements_limit())
        .fetch_all(db)
        .await?;
        let mut view = self
            .log_view(user, LogStream::Traffic, &["traffic", FLEET], &rows)
            .await?;
        let proxy_servers = sqlx::query_scalar::<_, i64>(
            "SELECT COUNT(DISTINCT server_id) FROM placements WHERE kind = 'proxy'",
        )
        .fetch_one(db)
        .await?;
        view.proxy_servers = usize::try_from(proxy_servers).unwrap_or_default();
        Ok(view)
    }

    /// A logs view of `rows`, granted by their placement ids.
    async fn logs_view(&self, user: Uuid, rows: &[Row]) -> Result<LogView, PagesError> {
        let ids: Vec<String> = rows.iter().map(|r| r.id.to_string()).collect();
        let subject: Vec<&str> = std::iter::once("logs")
            .chain(ids.iter().map(String::as_str))
            .collect();
        self.log_view(user, LogStream::Logs, &subject, rows).await
    }

    async fn log_view(
        &self,
        user: Uuid,
        stream: LogStream,
        subject: &[&str],
        rows: &[Row],
    ) -> Result<LogView, PagesError> {
        let targets = targets(self.store().read(), rows).await?;
        let log_days = crate::history::retention(self.store()).await?.event_days;
        Ok(LogView {
            stream,
            grant: self.grants().grant(user, subject, crate::store::now()),
            sources: sources(rows),
            targets,
            service: None,
            placement: None,
            servers_count: rows
                .iter()
                .map(|r| r.server_id)
                .collect::<HashSet<_>>()
                .len(),
            proxy_servers: 0,
            hidden: rows.first().map_or(0, |r| {
                usize::try_from(r.total)
                    .unwrap_or_default()
                    .saturating_sub(rows.len())
            }),
            log_days,
        })
    }
}

/// A service's current containers, running ones first, the first
/// [`super::MAX_PLACEMENTS`]: the ones its logs page streams. A container is
/// current while it runs, or while it is its slot's newest (by start, then
/// id) and none there runs.
async fn service_rows(db: &PgPool, service: Uuid) -> Result<Vec<Row>, sqlx::Error> {
    sqlx::query_as::<_, Row>(
        "SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
             p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
             COUNT(*) OVER () AS total
           FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id
           WHERE p.service_id = $1 AND (p.state = 'running' OR NOT EXISTS (
             SELECT 1 FROM placements newer
             WHERE newer.server_id = p.server_id AND newer.kind = p.kind
               AND newer.service IS NOT DISTINCT FROM p.service AND newer.id != p.id
               AND (newer.state = 'running'
                 OR COALESCE(newer.started_at, '-infinity') > COALESCE(p.started_at, '-infinity')
                 OR (COALESCE(newer.started_at, '-infinity') = COALESCE(p.started_at, '-infinity')
                   AND newer.id > p.id))))
           ORDER BY CASE WHEN p.state = 'running' THEN 0 ELSE 1 END, p.id LIMIT $2",
    )
    .bind(service)
    .bind(placements_limit())
    .fetch_all(db)
    .await
}

/// The running containers of a project's services, at most
/// [`super::MAX_PLACEMENTS`], every service's first before any service's
/// second: the ones its logs page streams. `None` for no such project.
async fn project_rows(db: &PgPool, project: Uuid) -> Result<Option<Vec<Row>>, sqlx::Error> {
    if sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(project)
        .fetch_optional(db)
        .await?
        .is_none()
    {
        return Ok(None);
    }
    let rows = sqlx::query_as::<_, Row>(
        "SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
             p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
             COUNT(*) OVER () AS total
           FROM placements p
           JOIN servers s ON s.id = p.server_id
           JOIN services sv ON sv.id = p.service_id
           WHERE sv.project_id = $1 AND p.state = 'running'
           ORDER BY row_number() OVER (PARTITION BY p.service_id ORDER BY p.id),
             p.service_id, p.id
           LIMIT $2",
    )
    .bind(project)
    .bind(placements_limit())
    .fetch_all(db)
    .await?;
    Ok(Some(rows))
}

/// What the viewer needs about each container it merges: a short name that
/// tells them apart, and a tone that stays the same for the same container
/// while the set doesn't change.
fn sources(rows: &[Row]) -> Vec<LogSource> {
    let mut per_server: HashMap<Uuid, usize> = HashMap::new();
    for row in rows {
        *per_server.entry(row.server_id).or_default() += 1;
    }
    let mut sorted: Vec<&Row> = rows.iter().collect();
    sorted.sort_by(|a, b| (&a.server_name, &a.name).cmp(&(&b.server_name, &b.name)));
    let tones: HashMap<Uuid, usize> = sorted
        .iter()
        .enumerate()
        .map(|(i, row)| (row.id, i % TONES))
        .collect();
    rows.iter()
        .map(|row| {
            let mut label = short_name(&row.server_name).to_owned();
            if per_server.get(&row.server_id).copied().unwrap_or_default() > 1 {
                label.push_str(" · ");
                label.push_str(row.kind.as_str());
            }
            LogSource {
                id: row.id,
                container_id: row.container_id.clone(),
                label,
                server: row.server_name.clone(),
                service_id: row.service_id,
                title: format!("{} on {}", shown_name(row), row.server_name),
                tone: tones.get(&row.id).copied().unwrap_or_default(),
            }
        })
        .collect()
}

/// How a container is named to people: by the service it runs (and its
/// kind, when that isn't the app), not by its long Docker name, which embeds
/// the service's and deployment's ids. A container of no service keeps its
/// own name.
fn shown_name(row: &Row) -> String {
    match &row.service_name {
        Some(service) if row.kind == ContainerKind::App => service.clone(),
        Some(service) => format!("{service} {}", row.kind.as_str()),
        None => row.name.clone(),
    }
}

/// For the proxy's request lines: the containers a proxy among `rows` can send
/// a request to, by the 12-character id meridian-node deploys them with, named by
/// service and deployment, such as `web #7fe467d1`.
async fn targets(db: &PgPool, rows: &[Row]) -> Result<StringMap, sqlx::Error> {
    let servers: Vec<Uuid> = rows
        .iter()
        .filter(|r| r.kind == ContainerKind::Proxy)
        .map(|r| r.server_id)
        .collect();
    if servers.is_empty() {
        return Ok(StringMap::default());
    }
    let apps = sqlx::query_as::<_, (String, String, Option<String>, Option<Uuid>)>(
        "SELECT p.container_id, COALESCE(sv.name, p.name), p.version, p.deployment_id
           FROM placements p LEFT JOIN services sv ON sv.id = p.service_id
         WHERE p.kind = 'app' AND p.server_id = ANY($1) ORDER BY p.id",
    )
    .bind(&servers[..])
    .fetch_all(db)
    .await?;
    let mut out = BTreeMap::new();
    for (container_id, service, version, deployment) in apps {
        let name = match (deployment, version.as_deref().filter(|v| !v.is_empty())) {
            (Some(deployment), _) => format!("{service} #{}", short_id(deployment)),
            (None, Some(version)) => {
                format!("{service} {}", version.chars().take(12).collect::<String>())
            }
            (None, None) => service,
        };
        let id = container_id.get(..12).unwrap_or(&container_id);
        out.insert(id.to_owned(), name);
    }
    Ok(StringMap(out))
}
