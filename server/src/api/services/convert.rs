use sqlx::PgExecutor;
use uuid::Uuid;

use crate::api::model;
use crate::auth::display_name;
use crate::deployments::Deployment;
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
        &mut settings.volume_path,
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
        old.volume_path != new.volume_path || old.volume_id != new.volume_id,
        old.memory_mib != new.memory_mib,
        old.cpu_millicores != new.cpu_millicores,
        old.watch_paths != new.watch_paths,
    ]
    .into_iter()
    .filter(|&differ| differ)
    .count()
}

pub fn deployment_out(d: &Deployment, actor: Option<(String, String)>) -> model::Deployment {
    let (actor, actor_email) = actor.unzip();
    model::Deployment {
        id: d.id,
        service_id: d.service_id,
        kind: d.kind,
        commit_sha: d.commit_sha.clone(),
        commit_message: d.commit_message.clone(),
        repo: d.settings.source.repo.clone(),
        branch: d.settings.source.branch.clone(),
        image: d.image.clone(),
        image_available: d.image.is_some() && d.image_removed_at.is_none(),
        status: d.status,
        error: d.error.clone(),
        actor,
        actor_email,
        created_at: d.created_at,
        started_at: d.started_at,
        finished_at: d.finished_at,
    }
}

pub async fn actor_of(
    db: impl PgExecutor<'_>,
    actor: Option<Uuid>,
) -> Result<Option<(String, String)>, sqlx::Error> {
    let Some(id) = actor else { return Ok(None) };
    Ok(sqlx::query_as::<_, (Option<String>, String)>(
        "SELECT name, email_address FROM users WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await?
    .map(|(name, email_address)| {
        (
            display_name(name.as_deref(), &email_address).to_owned(),
            email_address,
        )
    }))
}

pub async fn deployment_with_actor(
    db: impl PgExecutor<'_>,
    d: &Deployment,
) -> Result<model::Deployment, sqlx::Error> {
    Ok(deployment_out(d, actor_of(db, d.actor_id).await?))
}
