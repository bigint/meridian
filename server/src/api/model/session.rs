//! Signing in and out, and first run.

use serde::{Deserialize, Serialize};
use utoipa::ToSchema;
use uuid::Uuid;

// The signed-in user. `display_name` is the name, or the email address when
// they have none.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct User {
    pub id: Uuid,
    #[schema(required)]
    pub name: Option<String>,
    pub email_address: String,
    pub display_name: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct SessionInfo {
    pub user: User,
    pub version: String,
}

// No `Debug`: it carries a password. A missing key reads as blank.
#[derive(Clone, Deserialize, ToSchema)]
pub struct SignInRequest {
    #[serde(default)]
    #[schema(required)]
    pub email_address: String,
    #[serde(default)]
    #[schema(required)]
    pub password: String,
}

// No `Debug`: it carries the setup code and a password. A missing key reads
// as blank.
#[derive(Clone, Deserialize, ToSchema)]
pub struct FirstRunRequest {
    #[serde(default)]
    #[schema(required)]
    pub setup_code: String,
    #[serde(default)]
    #[schema(required)]
    pub name: String,
    #[serde(default)]
    #[schema(required)]
    pub email_address: String,
    #[serde(default)]
    #[schema(required)]
    pub password: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct FirstRunState {
    pub open: bool,
    /// The server's version, such as 0.9.2, or dev.
    pub version: String,
}
