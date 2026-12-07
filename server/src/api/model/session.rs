use serde::{Deserialize, Serialize};
use ts_rs::TS;

// `display_name` is the name, or the email address when they have none.
#[derive(Debug, Clone, Serialize, TS)]
pub struct User {
    pub name: Option<String>,
    pub email_address: String,
    pub display_name: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct SessionInfo {
    pub user: User,
    pub version: String,
}

// No `Debug`: it carries a password. A missing key reads as blank.
#[derive(Clone, Deserialize, TS)]
pub struct SignInRequest {
    #[serde(default)]
    pub email_address: String,
    #[serde(default)]
    pub password: String,
}

// No `Debug`: it carries the setup code and a password.
#[derive(Clone, Deserialize, TS)]
pub struct FirstRunRequest {
    #[serde(default)]
    pub setup_code: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub email_address: String,
    #[serde(default)]
    pub password: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct FirstRunState {
    pub open: bool,
    /// The server's version, such as 0.9.2, or dev.
    pub version: String,
}
