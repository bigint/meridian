use sqlx::PgExecutor;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::api::model;
use crate::auth::display_name;
use crate::deployments::{Kind, Status};
use crate::service::{Settings, Source};

pub fn source_in(mut source: Source) -> Source {
    for text in [
        &mut source.repo,
        &mut source.branch,
        &mut source.root_dir,
        &mut source.dockerfile_path,
        &mut source.image,
    ] {
        text.take_if(|text| text.trim().is_empty());
    }
    source
}

pub fn settings_in(mut settings: Settings) -> Settings {
    settings.source = source_in(settings.source);
    for text in [
        &mut settings.build_command,
        &mut settings.start_command,
        &mut settings.health_path,
    ] {
        text.take_if(|text| text.trim().is_empty());
    }
    settings
}

/// Each part of the source counts on its own.
pub fn changes(old: &Settings, new: &Settings) -> usize {
    let (o, n) = (&old.source, &new.source);
    [
        o.kind != n.kind,
        o.repo != n.repo,
        o.branch != n.branch,
        o.root_dir != n.root_dir,
        o.dockerfile_path != n.dockerfile_path,
        o.image != n.image,
        old.build_command != new.build_command,
        old.start_command != new.start_command,
        old.port != new.port,
        old.health_path != new.health_path,
        old.health_timeout != new.health_timeout,
        old.restart != new.restart,
        old.auto_deploy != new.auto_deploy,
        old.volume != new.volume,
        old.memory_mib != new.memory_mib,
        old.cpu_millicores != new.cpu_millicores,
        old.watch_paths != new.watch_paths,
    ]
    .into_iter()
    .filter(|&differ| differ)
    .count()
}

/// A deployment as the web sees it: [`deployment_columns`] read from `deployments d`, its actor `u` joined.
#[derive(sqlx::FromRow)]
pub struct DeploymentRow {
    id: Uuid,
    service_id: Uuid,
    kind: Kind,
    commit_sha: Option<String>,
    commit_message: Option<String>,
    repo: Option<String>,
    branch: Option<String>,
    image: Option<String>,
    image_available: bool,
    status: Status,
    error: Option<String>,
    created_at: OffsetDateTime,
    started_at: Option<OffsetDateTime>,
    finished_at: Option<OffsetDateTime>,
    actor_name: Option<String>,
    actor_email: Option<String>,
}

macro_rules! deployment_columns {
    () => {
        "d.id, d.service_id, d.kind, d.commit_sha, d.commit_message,
         d.settings -> 'source' ->> 'repo' AS repo, d.settings -> 'source' ->> 'branch' AS branch,
         d.image, d.image IS NOT NULL AND d.image_removed_at IS NULL AS image_available,
         d.status, d.error, d.created_at, d.started_at, d.finished_at,
         u.name AS actor_name, u.email_address AS actor_email"
    };
}
pub(crate) use deployment_columns;

impl From<DeploymentRow> for model::Deployment {
    fn from(r: DeploymentRow) -> Self {
        Self {
            id: r.id,
            service_id: r.service_id,
            kind: r.kind,
            commit_sha: r.commit_sha,
            commit_message: r.commit_message,
            repo: r.repo,
            branch: r.branch,
            image: r.image,
            image_available: r.image_available,
            status: r.status,
            error: r.error,
            actor: r
                .actor_email
                .as_deref()
                .map(|email| display_name(r.actor_name.as_deref(), email).to_owned()),
            actor_email: r.actor_email,
            created_at: r.created_at,
            started_at: r.started_at,
            finished_at: r.finished_at,
        }
    }
}

pub async fn deployment(
    db: impl PgExecutor<'_>,
    id: Uuid,
) -> Result<Option<model::Deployment>, sqlx::Error> {
    let row = sqlx::query_as::<_, DeploymentRow>(concat!(
        "SELECT ",
        deployment_columns!(),
        " FROM deployments d LEFT JOIN users u ON u.id = d.actor_id WHERE d.id = $1"
    ))
    .bind(id)
    .fetch_optional(db)
    .await?;
    Ok(row.map(Into::into))
}
