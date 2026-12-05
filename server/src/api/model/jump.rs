//! Jump: services, servers and projects by name.

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum JumpKind {
    Service,
    Server,
    Project,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct JumpResult {
    #[schema(inline)]
    pub kind: JumpKind,
    pub id: Uuid,
    pub name: String,
}

// Up to eight, best first.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct JumpResults {
    pub results: Vec<JumpResult>,
}

// `GET /api/jump`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct JumpParams {
    #[serde(default)]
    pub q: String,
}
