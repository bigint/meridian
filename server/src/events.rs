//! The audit trail: one row per change, recorded in the same write
//! transaction as the change it describes, so the trail never claims a change
//! that rolled back nor misses one that stuck.

use serde_json::{Map, Value};
use sqlx::PgExecutor;
use sqlx::types::Json;
use time::OffsetDateTime;
use uuid::Uuid;

/// An event's details: a JSON object that carries at least `summary`, the
/// sentence the events page shows.
pub type Details = Map<String, Value>;

/// Details with only a summary.
pub fn summary(text: impl Into<String>) -> Details {
    let mut details = Details::new();
    details.insert("summary".to_owned(), Value::String(text.into()));
    details
}

/// What kind of record an event is about. The names are the ones the events
/// page links by.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SubjectType {
    Account,
    AgentToken,
    Project,
    Server,
    Service,
    User,
}

impl SubjectType {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Account => "Account",
            Self::AgentToken => "AgentToken",
            Self::Project => "Project",
            Self::Server => "Server",
            Self::Service => "Service",
            Self::User => "User",
        }
    }
}

/// The record an event is about.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Subject {
    pub kind: SubjectType,
    pub id: Uuid,
}

/// One entry of the audit trail.
#[derive(Clone, Debug)]
pub struct Event<'a> {
    /// What happened, such as `service.created`.
    pub action: &'a str,
    /// Who did it; `None` is Meridian itself.
    pub actor: Option<Uuid>,
    pub subject: Option<Subject>,
    pub details: Details,
    pub at: OffsetDateTime,
}

#[derive(Debug, thiserror::Error)]
#[error("record event {action}")]
pub struct EventError {
    action: String,
    #[source]
    source: sqlx::Error,
}

/// Writes `event`. Pass the write transaction that makes the change.
pub async fn record(db: impl PgExecutor<'_>, event: Event<'_>) -> Result<(), EventError> {
    let subject_type = event.subject.map(|s| s.kind.as_str());
    let subject_id = event.subject.map(|s| s.id);
    let details = Json(&event.details);
    let at = event.at;
    sqlx::query(
        "INSERT INTO events (actor_id, action, subject_type, subject_id, details, created_at)
         VALUES ($1, $2, $3, $4, $5, $6)",
    )
    .bind(event.actor)
    .bind(event.action)
    .bind(subject_type)
    .bind(subject_id)
    .bind(details)
    .bind(at)
    .execute(db)
    .await
    .map_err(|source| EventError {
        action: event.action.to_owned(),
        source,
    })?;
    Ok(())
}
