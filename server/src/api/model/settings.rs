//! Settings: the install's place and the signed-in user.

use serde::{Deserialize, Serialize};
use utoipa::ToSchema;

use super::field::Field;
use super::session::User;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Settings {
    pub account: AccountSettings,
    pub user: User,
}

#[derive(Debug, Clone, Serialize, ToSchema, sqlx::FromRow)]
pub struct AccountSettings {
    #[schema(required)]
    pub location_name: Option<String>,
    #[schema(required)]
    pub latitude: Option<f64>,
    #[schema(required)]
    pub longitude: Option<f64>,
}

/// Every key is required, so a missing key is a 422 and never a clear. A blank location_name or a null latitude or longitude clears it.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct AccountSettingsRequest {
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

/// Every key is required, so a missing key is a 422. A blank password keeps the current one.
// No `Debug`: it carries a password.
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
}
