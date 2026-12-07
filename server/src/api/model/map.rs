use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

use super::common::{NamedRef, StringMap};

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

// A great-circle line from a site to the hub.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapPath {
    /// The site's key.
    pub site: Uuid,
    pub from: GeoPoint,
    pub to: GeoPoint,
    pub live: bool,
}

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
    /// For the label filters.
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// A blank or missing filter is no filter.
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
