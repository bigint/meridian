//! Settings: where the hub is, and the signed-in user's account.

use serde::{Deserialize, Serialize};
use utoipa::ToSchema;

use super::field::Field;
use super::session::User;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Settings {
    pub location: HubLocation,
    pub user: User,
}

// Where Meridian itself is, for the map.
#[derive(Debug, Clone, Serialize, ToSchema, sqlx::FromRow)]
pub struct HubLocation {
    #[schema(required)]
    pub location_name: Option<String>,
    #[schema(required)]
    pub latitude: Option<f64>,
    #[schema(required)]
    pub longitude: Option<f64>,
}

/// Every key is required, so a missing key is a 422 and never a clear. A blank location_name clears it; null latitude and longitude take the hub off the map.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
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

/// Every key but current_password is required, so a missing key is a 422. A blank password keeps the current one. Changing email_address or password needs current_password.
// No `Debug`: it carries passwords.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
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
    /// The password now: checked, and rate limited as a sign-in is, when the email address or the password changes.
    #[serde(default)]
    pub current_password: String,
}
