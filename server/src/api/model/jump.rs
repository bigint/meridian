use serde::{Deserialize, Serialize};
use ts_rs::TS;
use uuid::Uuid;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum JumpKind {
    Service,
    Server,
    Project,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct JumpResult {
    pub kind: JumpKind,
    pub id: Uuid,
    pub name: String,
}

// Up to eight, best first.
#[derive(Debug, Clone, Serialize, TS)]
pub struct JumpResults {
    pub results: Vec<JumpResult>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct JumpParams {
    #[serde(default)]
    #[ts(optional = nullable)]
    pub q: String,
}
