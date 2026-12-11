use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, Serialize, TS)]
pub struct Settings {
    pub location: HubLocation,
}

#[derive(Debug, Clone, Serialize, TS, sqlx::FromRow)]
pub struct HubLocation {
    pub location_name: Option<String>,
    pub latitude: Option<f64>,
    pub longitude: Option<f64>,
}

/// A blank location_name or null coordinates clear them.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct HubLocationRequest {
    pub location_name: Option<String>,
    pub latitude: Option<f64>,
    pub longitude: Option<f64>,
}

/// A blank password keeps the current one.
// No `Debug`: it carries passwords.
#[derive(Clone, Deserialize, TS)]
pub struct UserSettingsRequest {
    pub name: String,
    pub email_address: String,
    pub password: String,
    /// The password now: checked when the email address or the password changes.
    #[serde(default)]
    #[ts(optional = nullable)]
    pub current_password: String,
}
