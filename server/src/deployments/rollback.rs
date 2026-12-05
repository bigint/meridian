//! Rolling a service back to an earlier deployment.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde_json::json;
use time::OffsetDateTime;

use super::row::{self, Deployment, New};
use super::variables::set_variables;
use super::{DeployError, Kind, Status};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service;
use crate::store::Store;
use crate::vault::Vault;

/// Deploys an earlier deployment's image, settings and variables again.
/// They become the service's own, its draft is dropped, its queued,
/// building and deploying deployments are cancelled, and auto-deploy is
/// paused so the next push doesn't undo it. Only a deployment that went
/// live, active or since replaced, is one to roll back to: one that failed,
/// was cancelled or is still on its way never ran. Nor is one whose image
/// its builder's registry gave up.
pub async fn rollback(
    store: &Store,
    vault: Option<&Vault>,
    deployment_id: Uuid,
    actor: Uuid,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let old = row::get(&mut *tx, deployment_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    // Read under the write lock, as images are given up, so none goes
    // between this and the rollback.
    let went_live = matches!(old.status, Status::Active | Status::Removed);
    if !went_live || old.image.is_empty() || old.image_removed_at.is_some() {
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
    // A build or a deploy in progress is code being rolled back from: a
    // build stops, its builder hearing so at its next log write, and a
    // deploy stops too, so should the rollback fail, the active deployment
    // keeps serving rather than that code going out. None of them went
    // live, so none is one to roll back to.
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
