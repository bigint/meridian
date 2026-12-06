//! What every area shares: references by id and name, the string map, and
//! the `{id}` path.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

// Something the page links to: a server, a project, a service.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, ToSchema, sqlx::FromRow)]
pub struct NamedRef {
    pub id: Uuid,
    pub name: String,
}

// Labels, filters, variables: string keys to string values, sorted.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
#[serde(transparent)]
pub struct StringMap(pub BTreeMap<String, String>);

// The `{id}` of every path that names one row: a server, project, service,
// deployment or agent token. The contract shares it as the `ID` parameter.
#[derive(Debug, Clone, Copy, Deserialize, IntoParams)]
#[into_params(parameter_in = Path)]
pub struct IdParams {
    pub id: Uuid,
}
