//! The world map: servers placed on the globe by what Meridian already knows.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

use super::common::{NamedRef, StringMap};

// A point on the globe, in degrees.
#[derive(Debug, Clone, Copy, Serialize, ToSchema)]
pub struct GeoPoint {
    pub lat: f64,
    pub lng: f64,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapSite {
    pub key: Uuid,
    pub lat: f64,
    pub lng: f64,
    pub radius: f64,
    pub name: String,
    /// No server there is reporting fresh.
    pub stale: bool,
    pub regions: String,
    pub href: String,
    /// Its servers, by id.
    pub servers: Vec<NamedRef>,
}

// A great-circle line from a site to the hub: its agents' reports.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapPath {
    /// The site it leaves from: its key.
    pub site: Uuid,
    pub from: GeoPoint,
    pub to: GeoPoint,
    pub live: bool,
}

// Where Meridian itself is.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapHub {
    pub lat: f64,
    pub lng: f64,
    pub name: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct WorldMap {
    #[schema(required)]
    pub hub: Option<MapHub>,
    pub sites: Vec<MapSite>,
    pub flows: Vec<MapPath>,
    pub unlocated: Vec<String>,
    /// Each server label's values, by label, for the label filters.
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// `GET /api/map`. A blank or missing filter is no filter.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct GetMapParams {
    #[serde(default)]
    pub region: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub role: String,
}
