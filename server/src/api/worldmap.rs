//! The world map: sites and their flows to the hub, by latitude and
//! longitude for the page's globe. Servers only: no service is read.

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::board::{echo, label_filters};
use super::model::{GeoPoint, GetMapParams, MapHub, MapPath, MapSite, NamedRef, WorldMap};
use super::{ApiError, AppState, Query};
use crate::fleet::{self, Filters, Site};
use crate::store;

/// The hub's name when the account hasn't named its location.
const HUB_NAME: &str = "Meridian";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_map))
}

/// Servers on a world map, from what Meridian already knows
#[utoipa::path(
    get,
    path = "/api/map",
    operation_id = "getMap",
    params(GetMapParams),
    responses(
        (status = 200, description = "The map.", body = WorldMap),
    )
)]
async fn get_map(
    State(state): State<AppState>,
    Query(params): Query<GetMapParams>,
) -> Result<Json<WorldMap>, ApiError> {
    let filters = Filters {
        labels: label_filters(params.region, params.provider, params.role),
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let (servers, label_values) = fleet::hosts(&mut db, &filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let account = sqlx::query_as::<_, (Option<String>, Option<f64>, Option<f64>)>(
        "SELECT location_name, latitude, longitude FROM account WHERE id = 1",
    )
    .fetch_optional(&mut *db)
    .await?;
    drop(db);

    let location = account.and_then(|(location_name, latitude, longitude)| {
        Some((latitude?, longitude?, location_name))
    });
    let hub_name = location
        .as_ref()
        .and_then(|(_, _, name)| name.as_deref())
        .map(str::trim)
        .filter(|n| !n.is_empty())
        .unwrap_or(HUB_NAME);
    let hub = location.as_ref().map(|(lat, lng, _)| MapHub {
        lat: *lat,
        lng: *lng,
        name: hub_name.to_owned(),
    });

    let map = fleet::WorldMap::new(&servers);
    let places = map.places();
    let flows = hub
        .as_ref()
        .map_or_default(|hub| places.iter().map(|site| report_flow(site, hub)).collect());

    Ok(Json(WorldMap {
        sites: places.into_iter().map(site_json).collect(),
        flows,
        hub,
        unlocated: map
            .unlocated
            .iter()
            .map(|s| s.server.short_name().to_owned())
            .collect(),
        label_values,
        filters: echo(&filters, &[]),
    }))
}

/// A site's agents reporting to the hub: live while any reports fresh.
fn report_flow(site: &Site, hub: &MapHub) -> MapPath {
    let live = !site.stale();
    let heard = if live { "arriving" } else { "have stopped" };
    MapPath {
        from: GeoPoint {
            lat: site.lat,
            lng: site.lng,
        },
        to: GeoPoint {
            lat: hub.lat,
            lng: hub.lng,
        },
        title: format!("{}: agent reports {heard}", site.name()),
        live,
    }
}

/// A site, with its servers by id.
fn site_json(site: &Site) -> MapSite {
    let mut regions: Vec<&str> = Vec::new();
    for region in site.servers.iter().map(|s| s.label("region")) {
        if !region.is_empty() && !regions.contains(&region) {
            regions.push(region);
        }
    }
    MapSite {
        key: site.key,
        lat: site.lat,
        lng: site.lng,
        radius: site.radius(),
        name: site.name().to_owned(),
        stale: site.stale(),
        regions: regions.join(", "),
        href: place_path(site),
        servers: site
            .servers
            .iter()
            .map(|s| NamedRef {
                id: s.id(),
                name: s.name().to_owned(),
            })
            .collect(),
    }
}

/// Where a site links to: its one server, else the overview.
fn place_path(site: &Site) -> String {
    match site.servers.as_slice() {
        [only] => format!("/servers/{}", only.id()),
        _ => "/".to_owned(),
    }
}
