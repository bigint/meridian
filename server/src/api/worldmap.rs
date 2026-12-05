//! Owned by server-fleet: the world map.
//!
//! - `GET /api/map` (getMap): sites, links between them and flows to the hub,
//!   by latitude and longitude for the page's globe.

use std::collections::BTreeSet;
use std::fmt::Write as _;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::board::{cell_json, echo, label_filters, servers_json, services_json};
use super::model::{
    GeoPoint, GetMapParams, MapHub, MapPath, MapSite, NamedRef, ServiceCount, WorldMap,
};
use super::{ApiError, AppState, Query};
use crate::fleet::{self, Board, Filters, Site};
use crate::store;
use crate::words;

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
        project: params.project.filter(|id| !id.is_nil()),
        app_query: params.q.trim().to_owned(),
        service: params.service,
        group: "none".to_owned(),
        labels: label_filters(params.region, params.provider, params.role),
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let board = Board::load(&mut db, filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let account = sqlx::query_as::<_, (Option<String>, Option<f64>, Option<f64>)>(
        "SELECT location_name, latitude, longitude FROM account WHERE id = 1",
    )
    .fetch_optional(&mut *db)
    .await?;
    // Every service's name, whatever the filters, for the service picker.
    let services = sqlx::query_as::<_, (String, i64)>(
        "SELECT name, COUNT(*) AS count FROM services GROUP BY name ORDER BY name",
    )
    .fetch_all(&mut *db)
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

    let map = fleet::WorldMap::new(&board);
    let drawn = draw_sites(&board, &map, hub.as_ref());
    let links = links_json(&board, &map);

    let f = &board.filters;
    let filters = echo(f, &[("q", &f.app_query), ("service", &f.service)]);
    Ok(Json(WorldMap {
        hub,
        sites: drawn.sites,
        links,
        flows: drawn.flows,
        services: services_json(&board, &drawn.services),
        servers: servers_json(
            board
                .servers
                .values()
                .filter(|s| drawn.servers.contains(&s.id())),
        ),
        service_names: services
            .into_iter()
            .map(|(service, count)| ServiceCount {
                service,
                count: usize::try_from(count).unwrap_or_default(),
            })
            .collect(),
        unlocated: map
            .unlocated
            .iter()
            .map(|s| s.server.short_name().to_owned())
            .collect(),
        projects: board
            .projects
            .iter()
            .map(|p| NamedRef {
                id: p.id,
                name: p.name.clone(),
            })
            .collect(),
        label_values: board.label_values.clone(),
        filters,
    }))
}

/// The sites as the page draws them, with the flows to and from the hub,
/// and the services and servers they name.
struct Drawn {
    sites: Vec<MapSite>,
    flows: Vec<MapPath>,
    services: BTreeSet<Uuid>,
    servers: BTreeSet<Uuid>,
}

/// Every place, in [`fleet::WorldMap::places`] order, with a report flow
/// from each to the hub, then a deploy flow from the hub to each site being
/// deployed to.
fn draw_sites(board: &Board, map: &fleet::WorldMap, hub: Option<&MapHub>) -> Drawn {
    let mut drawn = Drawn {
        sites: Vec::new(),
        flows: Vec::new(),
        services: BTreeSet::new(),
        servers: BTreeSet::new(),
    };
    for site in map.places() {
        drawn.servers.extend(site.servers.iter().map(|s| s.id()));
        drawn.services.extend(site.cells.iter().map(|c| c.app_id));
        drawn.sites.push(site_json(board, site));
        if let Some(hub) = hub {
            let live = !site.stale();
            let heard = if live { "arriving" } else { "have stopped" };
            drawn.flows.push(MapPath {
                from: at(site),
                to: hub_at(hub),
                title: format!("{}: agent reports {heard}", site.name()),
                weight: 0.0,
                kind: "report".to_owned(),
                live,
            });
        }
    }
    if let Some(hub) = hub {
        drawn.flows.extend(
            map.sites
                .iter()
                .filter(|s| s.deploying)
                .map(|site| MapPath {
                    from: hub_at(hub),
                    to: at(site),
                    title: format!("Deploying to {}", site.name()),
                    weight: 0.0,
                    kind: "deploy".to_owned(),
                    live: true,
                }),
        );
    }
    drawn
}

/// Where a site is.
fn at(site: &Site) -> GeoPoint {
    GeoPoint {
        lat: site.lat,
        lng: site.lng,
    }
}

/// Where the hub is.
fn hub_at(hub: &MapHub) -> GeoPoint {
    GeoPoint {
        lat: hub.lat,
        lng: hub.lng,
    }
}

/// A site, with its cells by service then server.
fn site_json(board: &Board, site: &Site) -> MapSite {
    let mut cells = site.cells.clone();
    cells.sort_by(|a, b| {
        let (app_a, app_b) = (&board.apps[&a.app_id], &board.apps[&b.app_id]);
        let (srv_a, srv_b) = (&board.servers[&a.server_id], &board.servers[&b.server_id]);
        app_a
            .service
            .cmp(&app_b.service)
            .then_with(|| srv_a.name().cmp(srv_b.name()))
    });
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
        state: site.state(),
        stale: site.stale(),
        deploying: site.deploying,
        servers_count: site.servers.len(),
        regions: regions.join(", "),
        href: place_path(site),
        cells: cells.into_iter().map(cell_json).collect(),
    }
}

/// The links between sites, titled with the apps they share.
fn links_json(board: &Board, map: &fleet::WorldMap) -> Vec<MapPath> {
    map.links
        .iter()
        .map(|link| {
            let (from, to) = (&map.sites[link.from], &map.sites[link.to]);
            let names: Vec<&str> = link
                .apps
                .iter()
                .map(|id| board.apps[id].service.as_str())
                .collect();
            MapPath {
                from: at(from),
                to: at(to),
                title: format!(
                    "{} ↔ {}: {}",
                    from.name(),
                    to.name(),
                    words::sentence(&names)
                ),
                weight: link_weight(link.apps.len()),
                kind: "link".to_owned(),
                live: false,
            }
        })
        .collect()
}

/// A link's stroke width in screen pixels: 1.5 for one shared app, a little
/// thicker for each more, up to 3 at eight, to two decimals. A line, never a
/// band: the count itself is in the tooltip.
fn link_weight(apps: usize) -> f64 {
    let shared = f64::from(u8::try_from(apps.clamp(1, 8)).unwrap_or(8));
    ((1.5 + (shared - 1.0) * (1.5 / 7.0)) * 100.0 + 0.5).trunc() / 100.0
}

/// Where a site links to: its one server, else the board for its region,
/// else the board.
fn place_path(site: &Site) -> String {
    if let [only] = site.servers.as_slice() {
        return format!("/servers/{}", only.id());
    }
    match site.label_value("region") {
        "" => "/board".to_owned(),
        region => format!("/board?region={}", query_escape(region)),
    }
}

/// `s` escaped for a URL's query: letters, digits and `-_.~` stay, a space
/// is `+`, every other byte is `%XX`.
fn query_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for byte in s.bytes() {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(char::from(byte));
            }
            b' ' => out.push('+'),
            _ => {
                let _ = write!(out, "%{byte:02X}");
            }
        }
    }
    out
}
