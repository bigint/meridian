use serde::{Deserialize, Serialize};
use utoipa::ToSchema;

use super::field::Field;
use super::session::User;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Settings {
    pub location: HubLocation,
    pub user: User,
}

#[derive(Debug, Clone, Serialize, ToSchema, sqlx::FromRow)]
pub struct HubLocation {
    #[schema(required)]
    pub location_name: Option<String>,
    #[schema(required)]
    pub latitude: Option<f64>,
    #[schema(required)]
    pub longitude: Option<f64>,
}

/// Every key is required (a missing one is a 422); a blank location_name or null coordinates clear them.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct HubLocationRequest {
    #[serde(default)]
    #[schema(value_type = Option<String>, required)]
    pub location_name: Field<String>,
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub latitude: Field<f64>,
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub longitude: Field<f64>,
}

/// Every key but current_password is required. A blank password keeps the current one.
// No `Debug`: it carries passwords.
#[derive(Clone, Deserialize, ToSchema)]
pub struct UserSettingsRequest {
    #[serde(default)]
    #[schema(value_type = String, required)]
    pub name: Field<String>,
    #[serde(default)]
    #[schema(value_type = String, required)]
    pub email_address: Field<String>,
    #[serde(default)]
    #[schema(value_type = String, required)]
    pub password: Field<String>,
    /// The password now: checked when the email address or the password changes.
    #[serde(default)]
    pub current_password: String,
}
