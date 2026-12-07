use uuid::Uuid;

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;

use super::common::StringMap;
use crate::fleet::State;

#[derive(Debug, Clone, Serialize, TS)]
pub struct BoardService {
    pub id: Uuid,
    pub name: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct BoardServer {
    pub id: Uuid,
    pub name: String,
    pub short_name: String,
    pub labels: StringMap,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub last_seen_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct BoardCell {
    pub service_id: Uuid,
    pub server_id: Uuid,
    pub state: State,
    pub versions: Vec<String>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct AttentionItem {
    pub state: State,
    pub service_id: Option<Uuid>,
    pub server_id: Option<Uuid>,
    pub count: usize,
}

// Only the services and servers the cells name.
#[derive(Debug, Clone, Serialize, TS)]
pub struct Board {
    pub cells: Vec<BoardCell>,
    pub services: Vec<BoardService>,
    pub servers: Vec<BoardServer>,
}

// One server's cells; the server is the detail they sit in.
#[derive(Debug, Clone, Serialize, TS)]
pub struct ServerBoard {
    pub cells: Vec<BoardCell>,
    pub services: Vec<BoardService>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct BoardPage {
    #[serde(flatten)]
    pub board: Board,
    /// Only with no project.
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional = nullable)]
    pub attention: Option<Vec<AttentionItem>>,
    /// Only with no project.
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional = nullable)]
    pub getting_started: Option<GettingStarted>,
}

#[derive(Debug, Clone, Copy, Serialize, TS)]
pub struct GettingStarted {
    pub projects: bool,
    pub reports: bool,
    pub deploys: bool,
}

// A missing project is the whole fleet.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct GetBoardParams {
    #[ts(optional = nullable)]
    pub project: Option<Uuid>,
}
