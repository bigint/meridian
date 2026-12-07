use std::collections::{BTreeMap, HashMap};
use uuid::Uuid;

use meridian_proto::agent::snapshot::ContainerKind;
use sqlx::PgPool;

use super::traffic::FLEET;
use super::{Hub, placements_limit};
use crate::api::model::{
    LogPlacement, LogSource, LogStream, LogView, NamedRef, StringMap, short_id,
};
use crate::servers::short_name;

const TONES: usize = 8;

#[derive(Debug, thiserror::Error)]
#[error("live pages")]
pub struct PagesError(#[from] sqlx::Error);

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
    service_name: Option<String>,
    server_name: String,
    total: i64,
}

impl Hub {
    pub async fn service_logs(
        &self,
        user: Uuid,
        service: Uuid,
    ) -> Result<Option<LogView>, PagesError> {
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
        Ok(Some(self.logs_view(user, &rows).await?))
    }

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

    /// Every service gets one before any gets a second, so each is heard from.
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

    pub async fn project_log_containers(
        &self,
        project: Uuid,
    ) -> Result<Option<Vec<Uuid>>, PagesError> {
        let rows = project_rows(self.store().read(), project).await?;
        Ok(rows.map(|rows| rows.iter().map(|r| r.id).collect()))
    }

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
            placement: None,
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

/// A container is current while it runs, or while it is its slot's newest and none there runs.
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

/// A tone stays the same for the same container while the set doesn't change.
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

/// Not by its long Docker name, which embeds the service's and deployment's ids.
fn shown_name(row: &Row) -> String {
    match &row.service_name {
        Some(service) if row.kind == ContainerKind::App => service.clone(),
        Some(service) => format!("{service} {}", row.kind.as_str()),
        None => row.name.clone(),
    }
}

/// Keyed by the 12-character id meridian-node deploys them with.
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
