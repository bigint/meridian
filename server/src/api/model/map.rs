use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use super::common::{NamedRef, StringMap};

#[derive(Debug, Clone, Serialize, TS)]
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

// A line from a site to the hub.
#[derive(Debug, Clone, Serialize, TS)]
pub struct MapPath {
    /// The site's key.
    pub site: Uuid,
    pub live: bool,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct MapHub {
    pub lat: f64,
    pub lng: f64,
    pub name: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct WorldMap {
    pub hub: Option<MapHub>,
    pub sites: Vec<MapSite>,
    pub flows: Vec<MapPath>,
    pub unlocated: Vec<String>,
    /// For the label filters.
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// A blank or missing filter is no filter.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct GetMapParams {
    #[serde(default)]
    #[ts(optional = nullable)]
    pub region: String,
    #[serde(default)]
    #[ts(optional = nullable)]
    pub provider: String,
    #[serde(default)]
    #[ts(optional = nullable)]
    pub role: String,
}
