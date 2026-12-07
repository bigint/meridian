//! `fleet` calls the board's rows apps; the API calls them services.

use std::collections::BTreeSet;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use sqlx::PgConnection;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    self, AttentionItem, BoardCell, BoardPage, BoardServer, BoardService, GetBoardParams,
    GettingStarted, ServerBoard, StringMap,
};
use super::{ApiError, AppState, Query};
use crate::fleet::{Board, Cell, Filters, Host, LABELS};
use crate::servers::Labels;
use crate::store;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_board))
}

/// The services by servers grid; with no project, also what needs attention and the first steps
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
    let project = params.project.filter(|id| !id.is_nil());
    let filters = Filters {
        project,
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let board = Board::load(&mut db, filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let getting_started = match project {
        Some(_) => None,
        None => Some(getting_started(&mut db).await?),
    };
    drop(db);

    Ok(Json(BoardPage {
        board: board_json(&board),
        attention: project.is_none().then(|| attention_json(&board)),
        getting_started,
    }))
}

async fn getting_started(db: &mut PgConnection) -> Result<GettingStarted, ApiError> {
    let (projects, reports, deploys) = sqlx::query_as::<_, (bool, bool, bool)>(
        "SELECT EXISTS (SELECT 1 FROM projects) AS projects,
             EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS reports,
             EXISTS (SELECT 1 FROM deployments) AS deploys",
    )
    .fetch_one(db)
    .await?;
    Ok(GettingStarted {
        projects,
        reports,
        deploys,
    })
}

pub(super) fn label_filters(region: String, provider: String, role: String) -> Labels {
    LABELS
        .iter()
        .map(|l| (*l).to_owned())
        .zip([region, provider, role])
        .collect()
}

pub(super) fn echo(filters: &Filters) -> StringMap {
    StringMap(
        filters
            .labels
            .iter()
            .filter(|(_, value)| !value.is_empty())
            .map(|(key, value)| (key.clone(), value.clone()))
            .collect(),
    )
}

pub(super) fn board_json(board: &Board) -> model::Board {
    let ServerBoard { cells, services } = server_board_json(board);
    let ids: BTreeSet<Uuid> = cells.iter().map(|cell| cell.server_id).collect();
    model::Board {
        cells,
        services,
        servers: servers_json(board.servers.values().filter(|s| ids.contains(&s.id()))),
    }
}

pub(super) fn server_board_json(board: &Board) -> ServerBoard {
    let ids: BTreeSet<Uuid> = board.all_cells().iter().map(|cell| cell.app_id).collect();
    ServerBoard {
        cells: board.all_cells().iter().map(cell_json).collect(),
        services: services_json(board, &ids),
    }
}

fn attention_json(board: &Board) -> Vec<AttentionItem> {
    board
        .attention()
        .into_iter()
        .map(|item| AttentionItem {
            state: item.state,
            service_id: item.app_id,
            server_id: item.server_id,
            count: item.count,
        })
        .collect()
}

pub(super) fn services_json(board: &Board, ids: &BTreeSet<Uuid>) -> Vec<BoardService> {
    let mut out: Vec<BoardService> = ids
        .iter()
        .filter_map(|id| board.apps.get(id))
        .map(|app| BoardService {
            id: app.id,
            name: app.service.clone(),
        })
        .collect();
    out.sort_by(|a, b| a.name.cmp(&b.name).then(a.id.cmp(&b.id)));
    out
}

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
        labels: StringMap(host.server.labels.0.clone()),
        last_seen_at: host.server.last_seen_at,
    }
}

pub(super) fn cell_json(cell: &Cell) -> BoardCell {
    BoardCell {
        service_id: cell.app_id,
        server_id: cell.server_id,
        state: cell.state,
        versions: cell.versions.clone(),
    }
}
