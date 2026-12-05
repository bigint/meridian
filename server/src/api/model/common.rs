//! What every area shares: the error bodies and the answers built on them,
//! references by id and name, the string map, and the `{id}` path.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::openapi::RefOr;
use utoipa::openapi::response::Response;
use utoipa::{IntoParams, ToResponse, ToSchema};

use super::schema::json_response;

// Every error answer's body, but a form's and history's. `Error` is the
// contract's name; in Rust that name belongs to error types.
#[derive(Debug, Clone, Serialize, ToSchema)]
#[schema(as = Error)]
pub struct ErrorBody {
    pub error: String,
}

// A form's problems, by key; the 422 answer of every form. Keys are written
// sorted.
#[derive(Debug, Clone, Default, Serialize, ToSchema)]
pub struct FormErrors {
    pub errors: BTreeMap<String, Vec<String>>,
}

// The 400 answer of every route that reads a parameter or a body.
pub struct Unreadable;

impl<'r> ToResponse<'r> for Unreadable {
    fn response() -> (&'r str, RefOr<Response>) {
        json_response::<ErrorBody>(
            "Unreadable",
            "The request can't be read: its JSON body, or a path or query parameter, is missing or of the wrong type.",
        )
    }
}

// The 401 answer of every route behind the gate.
pub struct NotSignedIn;

impl<'r> ToResponse<'r> for NotSignedIn {
    fn response() -> (&'r str, RefOr<Response>) {
        json_response::<ErrorBody>("NotSignedIn", "Not signed in.")
    }
}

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
