//! The world map: servers placed on the globe by what Meridian already knows.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

use super::board::{BoardCell, BoardServer, BoardService};
use super::common::{NamedRef, StringMap};
use crate::fleet::State;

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
    pub state: State,
    pub stale: bool,
    pub deploying: bool,
    #[schema(value_type = isize)]
    pub servers_count: usize,
    pub regions: String,
    pub href: String,
    pub cells: Vec<BoardCell>,
}

// A great-circle line between two points: a link between servers or a flow to or from
// the hub.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapPath {
    pub from: GeoPoint,
    pub to: GeoPoint,
    pub title: String,
    pub weight: f64,
    pub kind: String,
    pub live: bool,
}

// Where Meridian itself is.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct MapHub {
    pub lat: f64,
    pub lng: f64,
    pub name: String,
}

// How many services, across projects, have this name.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceCount {
    pub service: String,
    #[schema(value_type = isize)]
    pub count: usize,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct WorldMap {
    #[schema(required)]
    pub hub: Option<MapHub>,
    pub sites: Vec<MapSite>,
    pub links: Vec<MapPath>,
    pub flows: Vec<MapPath>,
    pub services: Vec<BoardService>,
    pub servers: Vec<BoardServer>,
    /// Every service name, whatever the filters, for the service filter.
    pub service_names: Vec<ServiceCount>,
    pub unlocated: Vec<String>,
    pub projects: Vec<NamedRef>,
    /// Each server label's values, by label, for the label filters.
    pub label_values: BTreeMap<String, Vec<String>>,
    pub filters: StringMap,
}

// `GET /api/map`. A blank or missing filter is no filter.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct GetMapParams {
    pub project: Option<Uuid>,
    /// Part of a service's name, any case.
    #[serde(default)]
    pub q: String,
    /// A service's whole name.
    #[serde(default)]
    pub service: String,
    #[serde(default)]
    pub region: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub role: String,
}
