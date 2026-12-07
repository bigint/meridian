use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS, sqlx::FromRow)]
pub struct NamedRef {
    pub id: Uuid,
    pub name: String,
}

/// The id of what a request made.
#[derive(Debug, Clone, Copy, Serialize, TS)]
pub struct Created {
    pub id: Uuid,
}

// Labels, filters, variables: string keys to string values, sorted.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(transparent)]
pub struct StringMap(pub BTreeMap<String, String>);

// The contract shares it as the `ID` parameter.
#[derive(Debug, Clone, Copy, Deserialize)]
pub struct IdParams {
    pub id: Uuid,
}
