//! What every area shares: the error bodies, references by id and name, the
//! string map, and the `{id}` path.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

// Every error answer's body, but a form's and history's. `Error` is the
// contract's name; in Rust that name belongs to error types.
#[derive(Debug, Clone, Serialize, ToSchema)]
#[schema(as = Error)]
pub struct ErrorBody {
    pub error: String,
}

impl ErrorBody {
    pub fn new(error: impl Into<String>) -> Self {
        Self {
            error: error.into(),
        }
    }
}

// A form's problems, by key; the 422 answer of every form. Keys are written
// sorted, as Go's maps were.
#[derive(Debug, Clone, Default, Serialize, ToSchema)]
pub struct FormErrors {
    pub errors: BTreeMap<String, Vec<String>>,
}

impl FormErrors {
    /// The errors with one problem under one key.
    pub fn one(key: impl Into<String>, message: impl Into<String>) -> Self {
        let mut errors = Self::default();
        errors.add(key, message);
        errors
    }

    /// Adds a problem under a key, after any it has.
    pub fn add(&mut self, key: impl Into<String>, message: impl Into<String>) {
        self.errors
            .entry(key.into())
            .or_default()
            .push(message.into());
    }

    pub fn is_empty(&self) -> bool {
        self.errors.is_empty()
    }
}

// Something the page links to: an app, a server, a project, a service.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, ToSchema, sqlx::FromRow)]
pub struct NamedRef {
    pub id: i64,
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
    pub id: i64,
}
