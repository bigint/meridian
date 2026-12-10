use std::collections::BTreeMap;
use uuid::Uuid;

use time::OffsetDateTime;

use super::row::{self, Deployment, New};
use super::variables::set_variables;
use super::{DeployError, Kind, Status};
use crate::service;
use crate::store::Store;
use crate::vault::Vault;

pub async fn rollback(
    store: &Store,
    vault: &Vault,
    deployment_id: Uuid,
    actor: Uuid,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let old = row::get(&mut *tx, deployment_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    // Read under the write lock, as images are given up, so none goes in between.
    let went_live = matches!(old.status, Status::Active | Status::Removed);
    if !went_live || old.image.is_none() || old.image_removed_at.is_some() {
        return Err(DeployError::NoImage);
    }
    let svc = service::get(&mut *tx, old.service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    // A volume is attached and removed only on purpose, never by going back to an older build.
    let settings = service::Settings {
        volume_path: svc.settings.volume_path.clone(),
        volume_id: svc.settings.volume_id,
        ..old.settings.0.clone()
    };
    let vars = match &old.variables {
        Some(sealed) => service::open_deployment_variables(vault, svc.id, sealed)?,
        None => BTreeMap::default(),
    };
    service::set_settings(&mut *tx, svc.id, &settings, now).await?;
    set_variables(&mut tx, vault, svc.id, &vars, now).await?;
    if svc.settings.source.kind == service::SourceKind::Repo {
        service::pause_auto_deploy(&mut *tx, svc.id, now).await?;
    }
    // Stop builds and deploys too, so a failed rollback leaves the active one serving.
    sqlx::query(
        "UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status IN ('queued', 'building', 'deploying')",
    )
    .bind(now)
    .bind(svc.id)
    .execute(&mut *tx)
    .await?;
    let deployment = row::create(
        &mut tx,
        New {
            service_id: svc.id,
            actor_id: Some(actor),
            kind: Kind::Rollback,
            commit_sha: old.commit_sha.as_deref(),
            commit_message: old.commit_message.as_deref(),
            image: old.image.as_deref(),
            settings: &settings,
            variables: old.variables.as_deref(),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}
