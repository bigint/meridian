//! Cancelling a deployment before it has an image.

use serde_json::json;
use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::row::{self, Deployment};
use super::{DeployError, short};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service;

/// Stops a queued or building deployment for `actor`, and records it. A
/// builder hears so at its next log write. Pass a write transaction.
pub async fn cancel(
    conn: &mut PgConnection,
    deployment_id: Uuid,
    actor: Uuid,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let Some(cancelled) = row::cancel(&mut *conn, deployment_id, now).await? else {
        return Err(match row::get(&mut *conn, deployment_id).await? {
            Some(_) => DeployError::NotCancellable,
            None => DeployError::NotFound,
        });
    };
    let name = service::get(&mut *conn, cancelled.service_id)
        .await?
        .map_or_default(|svc| svc.name);
    let mut summary = format!("Cancelled a deployment of {name}");
    if !cancelled.commit_sha.is_empty() {
        summary = format!("{summary} at {}", short(&cancelled.commit_sha));
    }
    let mut details = events::summary(summary);
    details.insert("deployment_id".to_owned(), json!(cancelled.id));
    events::record(
        &mut *conn,
        Event {
            action: "deployment.cancelled",
            actor: Some(actor),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: cancelled.service_id,
            }),
            details,
            at: now,
        },
    )
    .await?;
    Ok(cancelled)
}
