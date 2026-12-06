//! The board: services by server, with states, attention items and the
//! getting-started steps. Its JSON is built here for the map and the server
//! page too. (`fleet` calls the board's rows apps; the API calls them
//! services.)

use std::collections::BTreeSet;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    self, AttentionItem, BoardCell, BoardPage, BoardServer, BoardService, GetBoardParams,
    GettingStarted, StringMap,
};
use super::{ApiError, AppState, Query};
use crate::fleet::{Board, Cell, Filters, Host, LABELS};
use crate::servers::Labels;
use crate::store;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_board))
}

/// The services by servers grid and what needs attention
#[utoipa::path(
    get,
    path = "/api/board",
    operation_id = "getBoard",
    params(GetBoardParams),
    responses(
        (status = 200, description = "The board.", body = BoardPage),
    )
)]
async fn get_board(
    State(state): State<AppState>,
    Query(params): Query<GetBoardParams>,
) -> Result<Json<BoardPage>, ApiError> {
    let filters = Filters {
        project: params.project.filter(|id| !id.is_nil()),
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let board = Board::load(&mut db, filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let (projects, reports, deploys) = sqlx::query_as::<_, (bool, bool, bool)>(
        "SELECT EXISTS (SELECT 1 FROM projects) AS projects,
             EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS reports,
             EXISTS (SELECT 1 FROM deployments) AS deploys",
    )
    .fetch_one(&mut *db)
    .await?;
    drop(db);

    Ok(Json(BoardPage {
        board: board_json(&board),
        getting_started: GettingStarted {
            projects,
            reports,
            deploys,
        },
    }))
}

/// The label filters a request asked for, by label.
pub(super) fn label_filters(region: String, provider: String, role: String) -> Labels {
    LABELS
        .iter()
        .map(|l| (*l).to_owned())
        .zip([region, provider, role])
        .collect()
}

/// The filters a page was shown with, for its form: the project, the
/// `extra` ones and the labels, each only when set.
pub(super) fn echo(filters: &Filters, extra: &[(&str, &str)]) -> StringMap {
    let project = filters.project.map_or_default(|id| id.to_string());
    let labels = filters
        .labels
        .iter()
        .map(|(key, value)| (key.as_str(), value.as_str()));
    StringMap(
        [("project", project.as_str())]
            .into_iter()
            .chain(extra.iter().copied())
            .chain(labels)
            .filter(|(_, value)| !value.is_empty())
            .map(|(key, value)| (key.to_owned(), value.to_owned()))
            .collect(),
    )
}

/// The JSON of a loaded board: every cell, and only the services and
/// servers they or the attention list name.
pub(super) fn board_json(board: &Board) -> model::Board {
    let mut services = BTreeSet::new();
    let mut servers = BTreeSet::new();
    let attention = board
        .attention()
        .into_iter()
        .map(|item| {
            services.extend(item.app_id);
            servers.extend(item.server_id);
            AttentionItem {
                state: item.state,
                service_id: item.app_id,
                server_id: item.server_id,
                count: item.count,
            }
        })
        .collect();
    let cells = board
        .all_cells()
        .iter()
        .map(|cell| {
            services.insert(cell.app_id);
            servers.insert(cell.server_id);
            cell_json(cell)
        })
        .collect();
    model::Board {
        attention,
        cells,
        services: services_json(board, &services),
        servers: servers_json(board.servers.values().filter(|s| servers.contains(&s.id()))),
    }
}

/// The board's services with these ids, by name then id.
pub(super) fn services_json(board: &Board, ids: &BTreeSet<Uuid>) -> Vec<BoardService> {
    let mut out: Vec<BoardService> = ids
        .iter()
        .filter_map(|id| board.apps.get(id))
        .map(|app| BoardService {
            id: app.id,
            name: app.service.clone(),
            project_id: app.project_id,
            project_name: app.project_name.clone(),
        })
        .collect();
    out.sort_by(|a, b| a.name.cmp(&b.name).then(a.id.cmp(&b.id)));
    out
}

/// These servers, by name then id.
pub(super) fn servers_json<'a>(hosts: impl Iterator<Item = &'a Host>) -> Vec<BoardServer> {
    let mut out: Vec<BoardServer> = hosts.map(server_json).collect();
    out.sort_by(|a, b| a.name.cmp(&b.name).then(a.id.cmp(&b.id)));
    out
}

fn server_json(host: &Host) -> BoardServer {
    BoardServer {
        id: host.id(),
        name: host.server.name.clone(),
        short_name: host.server.short_name().to_owned(),
        hostname: host.server.hostname.clone(),
        labels: StringMap(host.server.labels.0.clone()),
        reporting: host.reporting,
        stale: host.stale,
        last_seen_at: host.server.last_seen_at,
    }
}

pub(super) fn cell_json(cell: &Cell) -> BoardCell {
    BoardCell {
        service_id: cell.app_id,
        server_id: cell.server_id,
        state: cell.state,
        versions: cell.versions.clone(),
        version: optional(cell.version()),
    }
}

/// `s`, or `None` when it is blank.
fn optional(s: &str) -> Option<String> {
    (!s.is_empty()).then(|| s.to_owned())
}
