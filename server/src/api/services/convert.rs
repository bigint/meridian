//! A service's settings and its deployments as the API shows them, and back.

use sqlx::PgExecutor;
use uuid::Uuid;

use crate::api::model::{
    self, DeploymentKind, DeploymentStatus, RestartPolicy, ServiceRestart, ServiceSettings,
    ServiceSource, SourceKind,
};
use crate::auth::display_name;
use crate::deployments::{Deployment, Kind, Status};
use crate::service::{KIND_IMAGE, KIND_REPO, Restart, Settings, Source};

/// Stored settings that name a source kind or restart policy the API has no
/// word for. Settings are checked before they are stored, so this is a
/// database someone edited.
#[derive(Debug, thiserror::Error)]
#[error("stored settings: unknown {0} {1:?}")]
pub struct Unknown(&'static str, String);

pub fn source_out(source: &Source) -> Result<ServiceSource, Unknown> {
    let kind = match source.kind.as_str() {
        KIND_REPO => SourceKind::Repo,
        KIND_IMAGE => SourceKind::Image,
        other => return Err(Unknown("source kind", other.to_owned())),
    };
    Ok(ServiceSource {
        kind,
        repo: source.repo.clone(),
        branch: source.branch.clone(),
        root_dir: source.root_dir.clone(),
        dockerfile_path: source.dockerfile_path.clone(),
        image: source.image.clone(),
    })
}

pub fn source_in(source: ServiceSource) -> Source {
    Source {
        kind: match source.kind {
            SourceKind::Repo => KIND_REPO,
            SourceKind::Image => KIND_IMAGE,
        }
        .to_owned(),
        repo: source.repo,
        branch: source.branch,
        root_dir: source.root_dir,
        dockerfile_path: source.dockerfile_path,
        image: source.image,
    }
}

pub fn settings_out(settings: &Settings) -> Result<ServiceSettings, Unknown> {
    let policy = match settings.restart.policy.as_str() {
        "no" => RestartPolicy::No,
        "on-failure" => RestartPolicy::OnFailure,
        "always" => RestartPolicy::Always,
        other => return Err(Unknown("restart policy", other.to_owned())),
    };
    Ok(ServiceSettings {
        source: source_out(&settings.source)?,
        build_command: settings.build_command.clone(),
        start_command: settings.start_command.clone(),
        port: settings.port,
        health_path: settings.health_path.clone(),
        health_timeout: settings.health_timeout,
        restart: ServiceRestart {
            policy,
            max_retries: settings.restart.max_retries,
        },
        auto_deploy: settings.auto_deploy,
        volume_path: settings.volume_path.clone(),
        one_node: settings.one_node,
        memory_mib: settings.memory_mib,
        cpu_millicores: settings.cpu_millicores,
        watch_paths: settings.watch_paths.clone(),
    })
}

pub fn settings_in(settings: ServiceSettings) -> Settings {
    Settings {
        source: source_in(settings.source),
        build_command: settings.build_command,
        start_command: settings.start_command,
        port: settings.port,
        health_path: settings.health_path,
        health_timeout: settings.health_timeout,
        restart: Restart {
            policy: match settings.restart.policy {
                RestartPolicy::No => "no",
                RestartPolicy::OnFailure => "on-failure",
                RestartPolicy::Always => "always",
            }
            .to_owned(),
            max_retries: settings.restart.max_retries,
        },
        auto_deploy: settings.auto_deploy,
        volume_path: settings.volume_path,
        one_node: settings.one_node,
        memory_mib: settings.memory_mib,
        cpu_millicores: settings.cpu_millicores,
        watch_paths: settings.watch_paths,
    }
}

/// How many settings differ between `old` and `new`; each part of the
/// source counts on its own.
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
        old.volume_path != new.volume_path,
        old.one_node != new.one_node,
        old.memory_mib != new.memory_mib,
        old.cpu_millicores != new.cpu_millicores,
        old.watch_paths != new.watch_paths,
    ]
    .into_iter()
    .filter(|&differ| differ)
    .count()
}

impl From<Kind> for DeploymentKind {
    fn from(kind: Kind) -> Self {
        match kind {
            Kind::Push => Self::Push,
            Kind::Manual => Self::Manual,
            Kind::Rollback => Self::Rollback,
            Kind::Redeploy => Self::Redeploy,
        }
    }
}

impl From<Status> for DeploymentStatus {
    fn from(status: Status) -> Self {
        match status {
            Status::Queued => Self::Queued,
            Status::Building => Self::Building,
            Status::Deploying => Self::Deploying,
            Status::Active => Self::Active,
            Status::Failed => Self::Failed,
            Status::Cancelled => Self::Cancelled,
            Status::Removed => Self::Removed,
        }
    }
}

/// `d` as the API shows it; `actor` is who asked, if anyone.
pub fn deployment_out(d: &Deployment, actor: Option<String>) -> model::Deployment {
    model::Deployment {
        id: d.id,
        service_id: d.service_id,
        kind: d.kind.into(),
        commit_sha: d.commit_sha.clone(),
        commit_message: d.commit_message.clone(),
        repo: d.settings.source.repo.clone(),
        branch: d.settings.source.branch.clone(),
        image: d.image.clone(),
        image_available: !d.image.is_empty() && d.image_removed_at.is_none(),
        status: d.status.into(),
        error: d.error.clone(),
        actor,
        created_at: d.created_at,
        started_at: d.started_at,
        finished_at: d.finished_at,
    }
}

/// The display name of the user with id `actor`, if any is left.
pub async fn actor_name(
    db: impl PgExecutor<'_>,
    actor: Option<Uuid>,
) -> Result<Option<String>, sqlx::Error> {
    let Some(id) = actor else { return Ok(None) };
    Ok(
        sqlx::query_as::<_, (String, String)>(
            "SELECT name, email_address FROM users WHERE id = $1",
        )
        .bind(id)
        .fetch_optional(db)
        .await?
        .map(|(name, email_address)| display_name(&name, &email_address).to_owned()),
    )
}

/// `d` as the API shows it, with the name of who asked for it.
pub async fn deployment_with_actor(
    db: impl PgExecutor<'_>,
    d: &Deployment,
) -> Result<model::Deployment, sqlx::Error> {
    Ok(deployment_out(d, actor_name(db, d.actor_id).await?))
}
