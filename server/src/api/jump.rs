//! The jump box: services, servers and projects whose names match what was
//! typed, names that start with it first, then the shortest.

use std::cmp::Reverse;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{JumpKind, JumpParams, JumpResult, JumpResults};
use super::{ApiError, AppState, Query};

/// How many matches the menu shows; each query fetches as many.
const LIMIT: usize = 8;
/// The longest search kept, in characters.
const MAX_QUERY: usize = 100;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(jump))
}

/// Services, servers and projects whose names match, best first
#[utoipa::path(
    get,
    path = "/api/jump",
    operation_id = "jump",
    params(JumpParams),
    responses(
        (status = 200, description = "Up to eight matches.", body = JumpResults),
    )
)]
async fn jump(
    State(state): State<AppState>,
    Query(params): Query<JumpParams>,
) -> Result<Json<JumpResults>, ApiError> {
    let query: String = params.q.trim().chars().take(MAX_QUERY).collect();
    if query.is_empty() {
        return Ok(Json(JumpResults {
            results: Vec::new(),
        }));
    }
    let escaped = escape_like(&query);
    let pattern = format!("%{escaped}%");
    let prefix = format!("{escaped}%");
    let read = state.store.read();
    let limit = i64::try_from(LIMIT).unwrap_or(i64::MAX);

    // Each query already orders its own matches; the merge below orders
    // them all the same way.
    let services = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT id, name FROM services WHERE name ILIKE $1 ESCAPE '!'
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3",
    )
    .bind(&pattern)
    .bind(&prefix)
    .bind(limit)
    .fetch_all(read)
    .await?;
    let servers = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT id, name FROM servers
           WHERE deleted_at IS NULL AND (name ILIKE $1 ESCAPE '!' OR hostname ILIKE $1 ESCAPE '!')
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3",
    )
    .bind(&pattern)
    .bind(&prefix)
    .bind(limit)
    .fetch_all(read)
    .await?;
    let projects = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT id, name FROM projects WHERE name ILIKE $1 ESCAPE '!'
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3",
    )
    .bind(&pattern)
    .bind(&prefix)
    .bind(limit)
    .fetch_all(read)
    .await?;

    let services = services
        .into_iter()
        .map(|(id, name)| (JumpKind::Service, id, name));
    let servers = servers
        .into_iter()
        .map(|(id, name)| (JumpKind::Server, id, name));
    let projects = projects
        .into_iter()
        .map(|(id, name)| (JumpKind::Project, id, name));
    let mut results: Vec<JumpResult> = services
        .chain(servers)
        .chain(projects)
        .map(|(kind, id, name)| JumpResult { kind, id, name })
        .collect();
    let lower = query.to_lowercase();
    // Stable, so equal names keep the order services, servers, projects.
    results.sort_by_cached_key(|r| {
        (
            Reverse(r.name.to_lowercase().starts_with(&lower)),
            r.name.len(),
            r.name.clone(),
        )
    });
    results.truncate(LIMIT);
    Ok(Json(JumpResults { results }))
}

/// `text` with LIKE's wildcards escaped by the `!` the queries name as
/// ESCAPE.
fn escape_like(text: &str) -> String {
    let mut escaped = String::with_capacity(text.len());
    for c in text.chars() {
        if matches!(c, '!' | '%' | '_') {
            escaped.push('!');
        }
        escaped.push(c);
    }
    escaped
}
