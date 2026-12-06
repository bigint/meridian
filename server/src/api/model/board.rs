//! The board: services by servers and what needs attention.

use uuid::Uuid;

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};

use super::common::StringMap;
use crate::fleet::State;

// A service as the board and the map show it.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardService {
    pub id: Uuid,
    pub name: String,
    pub project_id: Uuid,
    pub project_name: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardServer {
    pub id: Uuid,
    pub name: String,
    pub short_name: String,
    pub hostname: String,
    pub labels: StringMap,
    pub reporting: bool,
    pub stale: bool,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_seen_at: Option<OffsetDateTime>,
}

// One service on one server. A blank version is null.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardCell {
    pub service_id: Uuid,
    pub server_id: Uuid,
    pub state: State,
    pub versions: Vec<String>,
    #[schema(required)]
    pub version: Option<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct AttentionItem {
    pub state: State,
    #[schema(required)]
    pub service_id: Option<Uuid>,
    #[schema(required)]
    pub server_id: Option<Uuid>,
    pub count: usize,
}

// Every cell by service name then server name, and only the services and
// servers they or the attention list name.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Board {
    pub attention: Vec<AttentionItem>,
    pub cells: Vec<BoardCell>,
    pub services: Vec<BoardService>,
    pub servers: Vec<BoardServer>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardPage {
    #[serde(flatten)]
    pub board: Board,
    pub getting_started: GettingStarted,
}

// What the empty board's first steps have done.
#[derive(Debug, Clone, Copy, Serialize, ToSchema)]
pub struct GettingStarted {
    pub projects: bool,
    pub reports: bool,
    pub deploys: bool,
}

// `GET /api/board`. A missing project is the whole fleet.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct GetBoardParams {
    pub project: Option<Uuid>,
}
