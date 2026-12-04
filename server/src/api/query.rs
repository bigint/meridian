//! Owned by server-mql: the explorer, which runs an MQL query over a range
//! and answers a page of rows and a histogram.
//!
//! - `POST /api/query` (runFleetQuery)
//! - `POST /api/projects/{id}/query` (runProjectQuery)

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::error::ApiError;
use super::extract::{JsonBody, Path};
use super::model::{
    ErrorBody, HistoryError, HistoryErrorCode, HistoryOff, HistoryUnavailable, IdParams,
    QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryInvalid, QueryRequest,
    QueryResult, QuerySource,
};
use super::state::AppState;
use crate::clickhouse::ClickHouseError;
use crate::mql::{self, Code, Page, Request, RunError, Source};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(run_fleet_query))
        .routes(routes!(run_project_query))
}

/// Run an MQL query across the fleet: a page of rows and a histogram
#[utoipa::path(
    post,
    path = "/api/query",
    operation_id = "runFleetQuery",
    request_body = QueryRequest,
    responses(
        (status = 200, description = "A page of rows, newest first, and the histogram of every row the query keeps.", body = QueryResult),
        (status = 401, description = "Not signed in."),
        (status = 409, response = HistoryOff),
        (status = 422, response = QueryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn run_fleet_query(
    State(state): State<AppState>,
    JsonBody(body): JsonBody<Option<QueryRequest>>,
) -> Result<Response, ApiError> {
    answer(&state, None, body).await
}

/// Run an MQL query in a project: a page of rows and a histogram
#[utoipa::path(
    post,
    path = "/api/projects/{id}/query",
    operation_id = "runProjectQuery",
    params(IdParams),
    request_body = QueryRequest,
    responses(
        (status = 200, description = "A page of rows, newest first, and the histogram of every row the query keeps.", body = QueryResult),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "No such project.", body = ErrorBody),
        (status = 409, response = HistoryOff),
        (status = 422, response = QueryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn run_project_query(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(body): JsonBody<Option<QueryRequest>>,
) -> Result<Response, ApiError> {
    let project = sqlx::query_scalar!("SELECT id FROM projects WHERE id = $1", id)
        .fetch_optional(state.store.read())
        .await?;
    if project.is_none() {
        return Err(ApiError::message(StatusCode::NOT_FOUND, "No such project."));
    }
    answer(&state, Some(id), body).await
}

/// Runs `body`'s query in `project`, or the fleet, and answers it: the page,
/// history off (409) or down (503), or what is wrong with the query (422).
async fn answer(
    state: &AppState,
    project: Option<i64>,
    body: Option<QueryRequest>,
) -> Result<Response, ApiError> {
    let ch = &state.clickhouse;
    if !ch.connected() {
        return Ok(history_down(HistoryErrorCode::Off));
    }
    if !ch.ready() {
        return Ok(history_down(HistoryErrorCode::Unavailable));
    }
    // A body of `null` reads as the zero request, as Go decodes it, so it
    // gets the same answer: from must be before to.
    let req = match body {
        Some(body) => Request {
            project,
            query: body.query,
            from: body.from,
            to: body.to,
            page: Page {
                before: body.before,
                after: body.after,
                limit: body.limit,
            },
            histogram: body.histogram.unwrap_or(true),
        },
        None => Request {
            project,
            query: String::new(),
            from: 0,
            to: 0,
            page: Page::default(),
            histogram: true,
        },
    };
    match mql::run(ch, &state.store, req).await {
        Ok(answer) => Ok(Json(result(answer)).into_response()),
        Err(RunError::Query(err)) => Ok(invalid(&err)),
        Err(RunError::ClickHouse(ClickHouseError::NotConnected)) => {
            Ok(history_down(HistoryErrorCode::Off))
        }
        Err(RunError::ClickHouse(ClickHouseError::Unavailable)) => {
            Ok(history_down(HistoryErrorCode::Unavailable))
        }
        // A failure while the connection went down is the connection's.
        Err(RunError::ClickHouse(_)) if ch.connected() && !ch.ready() => {
            Ok(history_down(HistoryErrorCode::Unavailable))
        }
        Err(err) => Err(ApiError::internal(err)),
    }
}

/// 409 history off, or 503 history unavailable.
fn history_down(code: HistoryErrorCode) -> Response {
    let status = match code {
        HistoryErrorCode::Off => StatusCode::CONFLICT,
        _ => StatusCode::SERVICE_UNAVAILABLE,
    };
    (
        status,
        Json(HistoryError {
            code,
            message: None,
        }),
    )
        .into_response()
}

/// 422 with what is wrong with the query or request.
fn invalid(err: &mql::Error) -> Response {
    let code = match err.code {
        Code::Parse => QueryErrorCode::Parse,
        Code::UnknownSource => QueryErrorCode::UnknownSource,
        Code::UnknownField => QueryErrorCode::UnknownField,
        Code::BadValue => QueryErrorCode::BadValue,
        Code::NotSupportedYet => QueryErrorCode::NotSupportedYet,
        Code::Range => QueryErrorCode::Range,
        Code::Page => QueryErrorCode::Page,
        Code::Limit => QueryErrorCode::Limit,
    };
    let body = QueryError {
        code,
        message: err.message.clone(),
        pos: err.pos,
    };
    (StatusCode::UNPROCESSABLE_ENTITY, Json(body)).into_response()
}

fn result(answer: mql::Answer) -> QueryResult {
    QueryResult {
        source: match answer.source {
            Source::Logs => QuerySource::Logs,
            Source::BuildLogs => QuerySource::BuildLogs,
            Source::Http => QuerySource::Http,
        },
        columns: answer
            .source
            .columns()
            .iter()
            .map(|&c| c.to_owned())
            .collect(),
        rows: answer.rows,
        before: answer.before,
        after: answer.after,
        oldest: answer.oldest,
        from: answer.from,
        to: answer.to,
        histogram: QueryHistogram {
            step: answer.step,
            buckets: answer
                .buckets
                .into_iter()
                .map(|b| QueryBucket {
                    t: b.t,
                    counts: b
                        .counts
                        .into_iter()
                        .map(|(g, n)| (g, i64::try_from(n).unwrap_or(i64::MAX)))
                        .collect(),
                })
                .collect(),
        },
        warnings: answer.warnings,
    }
}
