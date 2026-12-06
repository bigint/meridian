//! A service's settings and its deployments as the API shows them, and back.

use meridian_proto::node;
use sqlx::PgExecutor;
use uuid::Uuid;

use crate::api::model::{
    self, DeploymentKind, DeploymentStatus, RestartPolicy, ServiceRestart, ServiceSettings,
    ServiceSource, SourceKind,
};
use crate::auth::display_name;
use crate::deployments::{Deployment, Kind, Status};
use crate::service::{self, Restart, Settings, Source};

impl From<service::SourceKind> for SourceKind {
    fn from(kind: service::SourceKind) -> Self {
        match kind {
            service::SourceKind::Repo => Self::Repo,
            service::SourceKind::Image => Self::Image,
        }
    }
}

impl From<SourceKind> for service::SourceKind {
    fn from(kind: SourceKind) -> Self {
        match kind {
            SourceKind::Repo => Self::Repo,
            SourceKind::Image => Self::Image,
        }
    }
}

impl From<node::RestartPolicy> for RestartPolicy {
    fn from(policy: node::RestartPolicy) -> Self {
        match policy {
            node::RestartPolicy::No => Self::No,
            node::RestartPolicy::OnFailure => Self::OnFailure,
            node::RestartPolicy::Always => Self::Always,
        }
    }
}

impl From<RestartPolicy> for node::RestartPolicy {
    fn from(policy: RestartPolicy) -> Self {
        match policy {
            RestartPolicy::No => Self::No,
            RestartPolicy::OnFailure => Self::OnFailure,
            RestartPolicy::Always => Self::Always,
        }
    }
}

/// A form's text: a blank field is no value.
fn given(text: Option<String>) -> Option<String> {
    text.filter(|text| !text.trim().is_empty())
}

pub fn source_out(source: &Source) -> ServiceSource {
    ServiceSource {
        kind: source.kind.into(),
        repo: source.repo.clone(),
        branch: source.branch.clone(),
        root_dir: source.root_dir.clone(),
        dockerfile_path: source.dockerfile_path.clone(),
        image: source.image.clone(),
    }
}

pub fn source_in(source: ServiceSource) -> Source {
    Source {
        kind: source.kind.into(),
        repo: given(source.repo),
        branch: given(source.branch),
        root_dir: given(source.root_dir),
        dockerfile_path: given(source.dockerfile_path),
        image: given(source.image),
    }
}

pub fn settings_out(settings: &Settings) -> ServiceSettings {
    ServiceSettings {
        source: source_out(&settings.source),
        build_command: settings.build_command.clone(),
        start_command: settings.start_command.clone(),
        port: settings.port,
        health_path: settings.health_path.clone(),
        health_timeout: settings.health_timeout,
        restart: ServiceRestart {
            policy: settings.restart.policy.into(),
            max_retries: settings.restart.max_retries,
        },
        auto_deploy: settings.auto_deploy,
        volume_path: settings.volume_path.clone(),
        memory_mib: settings.memory_mib,
        cpu_millicores: settings.cpu_millicores,
        watch_paths: settings.watch_paths.clone(),
    }
}

pub fn settings_in(settings: ServiceSettings) -> Settings {
    Settings {
        source: source_in(settings.source),
        build_command: given(settings.build_command),
        start_command: given(settings.start_command),
        port: settings.port,
        health_path: given(settings.health_path),
        health_timeout: settings.health_timeout,
        restart: Restart {
            policy: settings.restart.policy.into(),
            max_retries: settings.restart.max_retries,
        },
        auto_deploy: settings.auto_deploy,
        volume_path: given(settings.volume_path),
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
        image_available: d.image.is_some() && d.image_removed_at.is_none(),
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
    Ok(sqlx::query_as::<_, (Option<String>, String)>(
        "SELECT name, email_address FROM users WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await?
    .map(|(name, email_address)| display_name(name.as_deref(), &email_address).to_owned()))
}

/// `d` as the API shows it, with the name of who asked for it.
pub async fn deployment_with_actor(
    db: impl PgExecutor<'_>,
    d: &Deployment,
) -> Result<model::Deployment, sqlx::Error> {
    Ok(deployment_out(d, actor_name(db, d.actor_id).await?))
}
