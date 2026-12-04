//! Owned by server-fleet: the board.
//!
//! - `GET /api/board` (getBoard): apps by server, with states, labels,
//!   filters, attention items and the getting-started steps.
//!
//! The JSON of a board, its cells, apps and servers is built here for the
//! map and the server page too.

use std::collections::BTreeSet;

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    self, AttentionItem, BoardApp, BoardCell, BoardGroup, BoardPage, BoardProject, BoardServer,
    BoardView, GetBoardParams, GettingStarted, StringMap,
};
use super::{ApiError, AppState, Query};
use crate::fleet::{Board, Cell, Filters, Host, LABELS, View};
use crate::servers::Labels;
use crate::store;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_board))
}

/// The apps by servers grid, what needs attention, and the filters
#[utoipa::path(
    get,
    path = "/api/board",
    operation_id = "getBoard",
    params(GetBoardParams),
    responses(
        (status = 200, description = "The board.", body = BoardPage),
        (status = 401, description = "Not signed in."),
    )
)]
async fn get_board(
    State(state): State<AppState>,
    Query(params): Query<GetBoardParams>,
) -> Result<Json<BoardPage>, ApiError> {
    let filters = Filters {
        project: params.project.filter(|id| *id != 0),
        app_query: params.app.trim().to_owned(),
        state: params.state,
        group: params.group,
        view: params.view,
        page: params.page.unwrap_or_default(),
        labels: label_filters(params.region, params.provider, params.role),
        ..Filters::default()
    };
    let mut db = state.store.read().begin().await?;
    let board = Board::load(&mut db, filters, store::now())
        .await
        .map_err(ApiError::internal)?;
    let started = sqlx::query!(
        r#"SELECT EXISTS (SELECT 1 FROM projects) AS "projects!: bool",
             EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS "reports!: bool",
             EXISTS (SELECT 1 FROM deployments) AS "deploys!: bool""#
    )
    .fetch_one(&mut *db)
    .await?;
    drop(db);

    let f = &board.filters;
    let state_filter = board.state_filter().map_or("", |s| s.as_str());
    let filters = echo(
        f,
        &[
            ("app", &f.app_query),
            ("state", state_filter),
            ("group", &f.group),
            ("view", &f.view),
        ],
    );
    Ok(Json(BoardPage {
        projects: board
            .projects
            .iter()
            .map(|p| BoardProject {
                id: p.id,
                name: p.name.clone(),
            })
            .collect(),
        getting_started: GettingStarted {
            projects: started.projects,
            reports: started.reports,
            deploys: started.deploys,
        },
        label_values: board.label_values.clone(),
        filters,
        board: board_json(&board),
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

/// The JSON of a loaded board: the page's groups, and only the apps and
/// servers they or the attention list name.
pub(super) fn board_json(board: &Board) -> model::Board {
    let page = board.page();
    let mut apps = BTreeSet::new();
    let mut servers = BTreeSet::new();

    let attention = board
        .attention()
        .into_iter()
        .map(|item| {
            apps.extend(item.app_id);
            servers.extend(item.server_id);
            AttentionItem {
                state: item.state.as_str().to_owned(),
                app_id: item.app_id,
                server_id: item.server_id,
                count: item.count,
            }
        })
        .collect();
    let groups = board
        .groups(&page)
        .into_iter()
        .map(|group| BoardGroup {
            cells: group
                .cells
                .iter()
                .map(|cell| {
                    apps.insert(cell.app_id);
                    servers.insert(cell.server_id);
                    cell_json(cell)
                })
                .collect(),
            name: group.name,
            rows: group.rows,
            columns: group.columns,
        })
        .collect();

    model::Board {
        view: match board.view() {
            View::Apps => BoardView::Apps,
            View::Servers => BoardView::Servers,
        },
        group_by: board.group_by().map(str::to_owned),
        state: board.state_filter().map(|s| s.as_str().to_owned()),
        page: count(page.number),
        pages: count(page.count),
        rows: page.rows,
        summary: board
            .summary()
            .into_iter()
            .map(|(state, n)| (state.as_str().to_owned(), n))
            .collect(),
        attention,
        groups,
        apps: apps_json(board, &apps),
        servers: servers_json(board.servers.values().filter(|s| servers.contains(&s.id()))),
    }
}

/// A count for a field the contract types as a plain integer.
fn count(n: usize) -> i64 {
    i64::try_from(n).unwrap_or(i64::MAX)
}

/// The board's apps with these ids, by name then id.
pub(super) fn apps_json(board: &Board, ids: &BTreeSet<i64>) -> Vec<BoardApp> {
    let mut out: Vec<BoardApp> = ids
        .iter()
        .filter_map(|id| board.apps.get(id))
        .map(|app| BoardApp {
            id: app.id,
            name: app.service.clone(),
            service: app.service.clone(),
            project_id: app.project_id,
            project_name: app.project_name.clone(),
            release: board.releases.get(&app.id).and_then(|v| optional(v)),
            release_url: None,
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
        app_id: cell.app_id,
        server_id: cell.server_id,
        state: cell.state.as_str().to_owned(),
        versions: cell.versions.clone(),
        version: optional(cell.version()),
        health: optional(&cell.health),
        release: optional(&cell.release),
        role_states: StringMap(
            cell.role_states
                .iter()
                .map(|(role, state)| (role.clone(), state.as_str().to_owned()))
                .collect(),
        ),
    }
}

/// `s`, or `None` when it is blank.
fn optional(s: &str) -> Option<String> {
    (!s.is_empty()).then(|| s.to_owned())
}
