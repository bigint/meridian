//! Owned by server-fleet: the world map.
//!
//! - `GET /api/map` (getMap): sites, arcs to the hub and labels.

use std::collections::{BTreeSet, HashMap};
use std::fmt::Write as _;

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::board::{apps_json, cell_json, echo, label_filters, servers_json};
use super::model::{
    GetMapParams, MapHub, MapLabel, MapPath, MapSite, NamedRef, ServiceCount, WorldMap,
};
use super::{ApiError, AppState, Query};
use crate::fleet::{self, Board, Filters, Hub, MAP_WIDTH, Site, arc, map_height, map_point};
use crate::store;
use crate::words;

/// How far report and deploy flows bow towards the equator, and links
/// towards the pole.
const FLOW_BEND: f64 = -0.12;
const LINK_BEND: f64 = 0.22;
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
        (status = 401, description = "Not signed in."),
    )
)]
async fn get_map(
    State(state): State<AppState>,
    Query(params): Query<GetMapParams>,
) -> Result<Json<WorldMap>, ApiError> {
    let filters = Filters {
        project: params.project.filter(|id| *id != 0),
        app_query: params.app.trim().to_owned(),
        service: params.service,
        group: "none".to_owned(),
        labels: label_filters(params.region, params.provider, params.role),
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let board = Board::load(&mut db, filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let account =
        sqlx::query!("SELECT location_name, latitude, longitude FROM account WHERE id = 1")
            .fetch_optional(&mut *db)
            .await?;
    // Every service's name, whatever the filters, for the service picker.
    let services = sqlx::query!(
        r#"SELECT name, COUNT(*) AS "count: i64" FROM services GROUP BY name ORDER BY name"#
    )
    .fetch_all(&mut *db)
    .await?;
    drop(db);

    let location = account.and_then(|a| Some((a.latitude?, a.longitude?, a.location_name)));
    let hub_name = location
        .as_ref()
        .and_then(|(_, _, name)| name.as_deref())
        .map(str::trim)
        .filter(|n| !n.is_empty())
        .unwrap_or(HUB_NAME);
    let hub = location.as_ref().map(|(lat, lng, _)| {
        let (x, y) = map_point(*lat, *lng);
        Hub {
            x,
            y,
            name: hub_name,
        }
    });

    let map = fleet::WorldMap::new(&board);
    let (labels, hub_label) = map.labels(hub.as_ref());
    let drawn = draw_sites(&board, &map, &labels, hub.as_ref());
    let links = links_json(&board, &map);

    let f = &board.filters;
    let filters = echo(f, &[("app", &f.app_query), ("service", &f.service)]);
    Ok(Json(WorldMap {
        width: MAP_WIDTH,
        height: map_height(),
        hub: hub.as_ref().map(|hub| MapHub {
            x: hub.x,
            y: hub.y,
            name: hub.name.to_owned(),
            label: hub_label.as_ref().map(label_json),
        }),
        sites: drawn.sites,
        links,
        flows: drawn.flows,
        apps: apps_json(&board, &drawn.apps),
        servers: servers_json(
            board
                .servers
                .values()
                .filter(|s| drawn.servers.contains(&s.id())),
        ),
        services: services
            .into_iter()
            .map(|s| ServiceCount {
                service: s.name,
                count: usize::try_from(s.count).unwrap_or_default(),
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
/// and the apps and servers they name.
struct Drawn {
    sites: Vec<MapSite>,
    flows: Vec<MapPath>,
    apps: BTreeSet<i64>,
    servers: BTreeSet<i64>,
}

/// Every place, in [`fleet::WorldMap::places`] order, with a report flow
/// from each to the hub, then a deploy flow from the hub to each site being
/// deployed to.
fn draw_sites(
    board: &Board,
    map: &fleet::WorldMap,
    labels: &HashMap<i64, fleet::MapLabel>,
    hub: Option<&Hub>,
) -> Drawn {
    let mut drawn = Drawn {
        sites: Vec::new(),
        flows: Vec::new(),
        apps: BTreeSet::new(),
        servers: BTreeSet::new(),
    };
    for site in map.places() {
        drawn.servers.extend(site.servers.iter().map(|s| s.id()));
        drawn.apps.extend(site.cells.iter().map(|c| c.app_id));
        drawn
            .sites
            .push(site_json(board, site, labels.get(&site.key)));
        if let Some(hub) = hub {
            let live = !site.stale();
            let heard = if live { "arriving" } else { "have stopped" };
            drawn.flows.push(MapPath {
                d: arc(site.x, site.y, hub.x, hub.y, FLOW_BEND),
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
                    d: arc(hub.x, hub.y, site.x, site.y, FLOW_BEND),
                    title: format!("Deploying to {}", site.name()),
                    weight: 0.0,
                    kind: "deploy".to_owned(),
                    live: true,
                }),
        );
    }
    drawn
}

/// A site, with its cells by app then server.
fn site_json(board: &Board, site: &Site, label: Option<&fleet::MapLabel>) -> MapSite {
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
        x: site.x,
        y: site.y,
        radius: site.radius(),
        name: site.name().to_owned(),
        state: site.state().as_str().to_owned(),
        stale: site.stale(),
        deploying: site.deploying,
        servers_count: site.servers.len(),
        regions: regions.join(", "),
        href: place_path(site),
        label: label.map(label_json),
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
                d: arc(from.x, from.y, to.x, to.y, LINK_BEND),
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

/// A link's stroke width: thicker for more shared apps, up to eight, to two
/// decimals.
fn link_weight(apps: usize) -> f64 {
    let shared = f64::from(u8::try_from(apps.min(8)).unwrap_or(8));
    ((1.4 + shared * 0.6) * 100.0 + 0.5).trunc() / 100.0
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

fn label_json(label: &fleet::MapLabel) -> MapLabel {
    MapLabel {
        text: label.text.clone(),
        x: label.x,
        y: label.y,
        anchor: label.anchor.to_owned(),
        leader: label.leader.map(Vec::from),
    }
}
