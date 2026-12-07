use serde::{Deserialize, Serialize};
use ts_rs::TS;

use super::field::Field;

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

/// Every key is required (a missing one is a 422); a blank location_name or null coordinates clear them.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct HubLocationRequest {
    #[serde(default)]
    #[ts(as = "Option<String>")]
    pub location_name: Field<String>,
    #[serde(default)]
    #[ts(as = "Option<f64>")]
    pub latitude: Field<f64>,
    #[serde(default)]
    #[ts(as = "Option<f64>")]
    pub longitude: Field<f64>,
}

/// Every key but current_password is required. A blank password keeps the current one.
// No `Debug`: it carries passwords.
#[derive(Clone, Deserialize, TS)]
pub struct UserSettingsRequest {
    #[serde(default)]
    #[ts(as = "String")]
    pub name: Field<String>,
    #[serde(default)]
    #[ts(as = "String")]
    pub email_address: Field<String>,
    #[serde(default)]
    #[ts(as = "String")]
    pub password: Field<String>,
    /// The password now: checked when the email address or the password changes.
    #[serde(default)]
    #[ts(optional = nullable)]
    pub current_password: String,
}
