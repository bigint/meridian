//! The world map: servers placed by what Meridian already knows.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

use super::board::{BoardApp, BoardCell, BoardServer};
use super::common::{NamedRef, StringMap};

// A label on the map, and the line from it to its point when it was moved
// off it.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapLabel {
    pub text: String,
    pub x: f64,
    pub y: f64,
    pub anchor: String,
    #[schema(required)]
    pub leader: Option<Vec<f64>>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapSite {
    pub key: i64,
    pub x: f64,
    pub y: f64,
    pub radius: f64,
    pub name: String,
    pub state: String,
    pub stale: bool,
    pub deploying: bool,
    #[schema(value_type = isize)]
    pub servers_count: usize,
    pub regions: String,
    pub href: String,
    #[schema(required)]
    pub label: Option<MapLabel>,
    pub cells: Vec<BoardCell>,
}

// An SVG path: a mesh link or a flow of requests.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapPath {
    pub d: String,
    pub title: String,
    pub weight: f64,
    pub kind: String,
    pub live: bool,
}

// Where Meridian itself is.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapHub {
    pub x: f64,
    pub y: f64,
    pub name: String,
    #[schema(required)]
    pub label: Option<MapLabel>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceCount {
    pub service: String,
    #[schema(value_type = isize)]
    pub count: usize,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct WorldMap {
    pub width: f64,
    pub height: f64,
    #[schema(required)]
    pub hub: Option<MapHub>,
    pub sites: Vec<MapSite>,
    pub links: Vec<MapPath>,
    pub flows: Vec<MapPath>,
    pub apps: Vec<BoardApp>,
    pub servers: Vec<BoardServer>,
    pub services: Vec<ServiceCount>,
    pub unlocated: Vec<String>,
    pub projects: Vec<NamedRef>,
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// `GET /api/map`. A blank or missing filter is no filter.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct GetMapParams {
    pub project: Option<i64>,
    #[serde(default)]
    pub app: String,
    #[serde(default)]
    pub service: String,
    #[serde(default)]
    pub region: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub role: String,
}
