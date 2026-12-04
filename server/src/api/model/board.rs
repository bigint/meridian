//! The board: apps by servers, what needs attention, and the filters.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};

use super::common::StringMap;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardApp {
    pub id: i64,
    pub name: String,
    pub service: String,
    pub project_id: i64,
    pub project_name: String,
    #[schema(required)]
    pub release: Option<String>,
    #[schema(required)]
    pub release_url: Option<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardServer {
    pub id: i64,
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

// One app on one server. Blank health, release and version are null.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardCell {
    pub app_id: i64,
    pub server_id: i64,
    pub state: String,
    pub versions: Vec<String>,
    #[schema(required)]
    pub version: Option<String>,
    #[schema(required)]
    pub health: Option<String>,
    #[schema(required)]
    pub release: Option<String>,
    pub role_states: StringMap,
}

// `rows` and `columns` are app and server ids.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardGroup {
    pub name: String,
    pub rows: Vec<i64>,
    pub columns: Vec<i64>,
    pub cells: Vec<BoardCell>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct AttentionItem {
    pub state: String,
    #[schema(required)]
    pub app_id: Option<i64>,
    #[schema(required)]
    pub server_id: Option<i64>,
    #[schema(value_type = isize)]
    pub count: usize,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum BoardView {
    Apps,
    Servers,
}

// `summary` counts cells by state, every state present.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Board {
    #[schema(inline)]
    pub view: BoardView,
    #[schema(required)]
    pub group_by: Option<String>,
    #[schema(required)]
    pub state: Option<String>,
    #[schema(value_type = isize)]
    pub page: i64,
    #[schema(value_type = isize)]
    pub pages: i64,
    #[schema(value_type = isize)]
    pub rows: usize,
    #[schema(value_type = BTreeMap<String, isize>)]
    pub summary: BTreeMap<String, usize>,
    pub attention: Vec<AttentionItem>,
    pub groups: Vec<BoardGroup>,
    pub apps: Vec<BoardApp>,
    pub servers: Vec<BoardServer>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardProject {
    pub id: i64,
    pub name: String,
}

// What the empty board's first steps have done.
#[derive(Debug, Clone, Copy, Serialize, ToSchema)]
pub struct GettingStarted {
    pub projects: bool,
    pub reports: bool,
    pub deploys: bool,
}

// The board's page: the board, and what its filters choose from.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BoardPage {
    #[serde(flatten)]
    pub board: Board,
    pub projects: Vec<BoardProject>,
    pub getting_started: GettingStarted,
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// `GET /api/board`. A blank or missing filter is no filter.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct GetBoardParams {
    pub project: Option<i64>,
    #[serde(default)]
    pub app: String,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub group: String,
    #[serde(default)]
    pub view: String,
    #[param(value_type = Option<isize>)]
    pub page: Option<i64>,
    #[serde(default)]
    pub region: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub role: String,
}
