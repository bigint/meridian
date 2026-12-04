//! Rolling a service back to an earlier deployment.

use std::collections::BTreeMap;

use serde_json::json;
use time::OffsetDateTime;

use super::row::{self, Deployment, New};
use super::variables::set_variables;
use super::{DeployError, Kind, Status};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service;
use crate::store::{Store, Tx};
use crate::vault::Vault;

/// Deploys an earlier deployment's image, settings and variables again.
/// They become the service's own, its draft is dropped, its queued and
/// building deployments are cancelled, and auto-deploy is paused so the next
/// push doesn't undo it. A deployment whose image its builder's registry
/// gave up has none to roll back to.
pub async fn rollback(
    store: &Store,
    vault: Option<&Vault>,
    deployment_id: i64,
    actor: i64,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let old = row::get(&mut *tx, deployment_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    if old.image.is_empty() || image_removed(&mut tx, old.id).await? {
        return Err(DeployError::NoImage);
    }
    let svc = service::get(&mut *tx, old.service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let vars = match &old.variables {
        Some(sealed) => {
            let vault = vault.ok_or(DeployError::NoVault)?;
            service::open_deployment_variables(vault, svc.id, sealed)?
        }
        None => BTreeMap::default(),
    };
    service::set_settings(&mut *tx, svc.id, &old.settings, now).await?;
    set_variables(&mut tx, vault, svc.id, &vars, now).await?;
    service::pause_auto_deploy(&mut *tx, svc.id, now).await?;
    // A build in progress is code being rolled back from: it stops, and its
    // builder hears so at its next log write.
    sqlx::query(
        "UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status IN ('queued', 'building')",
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
            commit_sha: &old.commit_sha,
            commit_message: &old.commit_message,
            image: &old.image,
            settings: &old.settings,
            variables: old.variables.as_deref(),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    let mut details = events::summary(format!(
        "Rolled {} back to deployment {}; auto-deploy is paused",
        svc.name, old.id
    ));
    details.insert("deployment_id".to_owned(), json!(deployment.id));
    details.insert("from".to_owned(), json!(old.id));
    events::record(
        &mut *tx,
        Event {
            action: "deployment.rolled_back",
            actor: Some(actor),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details,
            at: now,
        },
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}

/// Whether deployment `id`'s image was given up, to be deleted from its
/// builder's registry: it no longer deploys. Read under the write lock, as
/// images are given up, so none goes between this and the rollback.
async fn image_removed(tx: &mut Tx, id: i64) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT image_removed_at IS NOT NULL FROM deployments WHERE id = $1",
    )
    .bind(id)
    .fetch_one(&mut **tx)
    .await
}
