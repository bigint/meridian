//! The audit trail.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct EventInfo {
    pub id: Uuid,
    /// `kind.what`, the kind one of `deployment`, `service`, `project`, `server`, `join_token`, `agent_token`, `variables`, `integration`, `database`, `settings` or `user`.
    pub action: String,
    pub summary: String,
    pub actor_name: String,
    /// `Project`, `Service`, `Server`, `AgentToken`, `User` or `Account`. A deployment's events are its service's.
    #[schema(required)]
    pub subject_type: Option<String>,
    #[schema(required)]
    pub subject_id: Option<Uuid>,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
}

// Fifty events, newest first; `more` says there is another page.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct EventPage {
    pub events: Vec<EventInfo>,
    #[schema(value_type = isize)]
    pub page: i64,
    pub more: bool,
}

// `GET /api/events`. A blank action is every action; pages below 1 are the
// first.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct ListEventsParams {
    #[serde(default)]
    pub action: String,
    #[param(value_type = Option<isize>)]
    pub page: Option<i64>,
    /// Only events about the project or one of its services that still exists. 0 or absent is every event.
    pub project_id: Option<Uuid>,
}
