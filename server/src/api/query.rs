//! The explorer: a source and filters over a range, answered as a page of
//! rows and a histogram, for the fleet or one project.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;
use uuid::Uuid;

use super::error::ApiError;
use super::extract::{JsonBody, Path};
use super::history::HistoryFailure;
use super::model::{IdParams, QueryRequest, QueryResult};
use super::state::AppState;
use crate::explore::{self, RunError};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(run_fleet_query))
        .routes(routes!(run_project_query))
}

/// Read rows across the fleet: a page of rows and a histogram
#[utoipa::path(
    post,
    path = "/api/query",
    operation_id = "runFleetQuery",
    request_body = QueryRequest,
    responses(
        (status = 200, description = "A page of rows, newest first, and the histogram of every row the filters keep.", body = QueryResult),
    )
)]
async fn run_fleet_query(
    State(state): State<AppState>,
    JsonBody(body): JsonBody<QueryRequest>,
) -> Result<Response, ApiError> {
    answer(&state, None, body).await
}

/// Read rows in a project: a page of rows and a histogram
#[utoipa::path(
    post,
    path = "/api/projects/{id}/query",
    operation_id = "runProjectQuery",
    params(IdParams),
    request_body = QueryRequest,
    responses(
        (status = 200, description = "A page of rows, newest first, and the histogram of every row the filters keep.", body = QueryResult),
    )
)]
async fn run_project_query(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<QueryRequest>,
) -> Result<Response, ApiError> {
    let project = sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(id)
        .fetch_optional(state.store.read())
        .await?;
    if project.is_none() {
        return Err(ApiError::not_found("project"));
    }
    answer(&state, Some(id), body).await
}

/// Runs `body`'s read in `project`, or the fleet, and answers it: the page,
/// history down (503), or what is wrong with the request (422).
async fn answer(
    state: &AppState,
    project: Option<Uuid>,
    body: QueryRequest,
) -> Result<Response, ApiError> {
    let ch = &state.clickhouse;
    if let Err(down) = HistoryFailure::check(ch) {
        return Ok(down.into_response());
    }
    // A ClickHouse failure answers as history's do.
    match explore::run(ch, &state.store, project, &body).await {
        Ok(result) => Ok(Json(result).into_response()),
        Err(RunError::Query(err)) => {
            Ok((StatusCode::UNPROCESSABLE_ENTITY, Json(err)).into_response())
        }
        Err(RunError::ClickHouse(err)) => Ok(HistoryFailure::of(ch, err).into_response()),
        Err(err) => Err(ApiError::internal(err)),
    }
}
