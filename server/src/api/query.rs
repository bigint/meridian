//! The explorer: a source and filters over a range, answered as a page of
//! rows and a histogram.
//!
//! - `POST /api/query` (runFleetQuery)
//! - `POST /api/projects/{id}/query` (runProjectQuery)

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
use super::model::{
    ErrorBody, HistoryUnavailable, IdParams, QueryBucket, QueryError, QueryErrorCode,
    QueryHistogram, QueryInvalid, QueryLevel, QueryRequest, QueryResult, QuerySource, QueryStatus,
    QueryStream,
};
use super::state::AppState;
use crate::explore::{
    self, Code, Filters, Level, Page, Request, RunError, Source, StatusClass, Stream,
};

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
        (status = 422, response = QueryInvalid),
        (status = 503, response = HistoryUnavailable),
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
        (status = 404, description = "No such project.", body = ErrorBody),
        (status = 422, response = QueryInvalid),
        (status = 503, response = HistoryUnavailable),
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
    let req = Request {
        project,
        filters: filters(&body),
        from: body.from,
        to: body.to,
        page: Page {
            before: body.before,
            after: body.after,
            limit: body.limit,
        },
        histogram: body.histogram.unwrap_or(true),
    };
    // A ClickHouse failure answers as history's do.
    match explore::run(ch, &state.store, req).await {
        Ok(answer) => Ok(Json(result(answer)).into_response()),
        Err(RunError::Query(err)) => Ok(invalid(&err)),
        Err(RunError::ClickHouse(err)) => Ok(HistoryFailure::of(ch, err).into_response()),
        Err(err) => Err(ApiError::internal(err)),
    }
}

fn filters(body: &QueryRequest) -> Filters {
    Filters {
        source: match body.source {
            QuerySource::Logs => Source::Logs,
            QuerySource::BuildLogs => Source::BuildLogs,
            QuerySource::Http => Source::Http,
        },
        service: body.service,
        server: body.server,
        deployment: body.deployment,
        replica: body.replica.clone(),
        levels: body
            .levels
            .iter()
            .map(|l| match l {
                QueryLevel::Debug => Level::Debug,
                QueryLevel::Info => Level::Info,
                QueryLevel::Warn => Level::Warn,
                QueryLevel::Error => Level::Error,
            })
            .collect(),
        stream: body.stream.map(|s| match s {
            QueryStream::Stdout => Stream::Stdout,
            QueryStream::Stderr => Stream::Stderr,
        }),
        status: body
            .status
            .iter()
            .map(|c| match c {
                QueryStatus::S2xx => StatusClass::S2xx,
                QueryStatus::S3xx => StatusClass::S3xx,
                QueryStatus::S4xx => StatusClass::S4xx,
                QueryStatus::S5xx => StatusClass::S5xx,
            })
            .collect(),
        search: body.search.clone(),
    }
}

/// 422 with what is wrong with the request.
fn invalid(err: &explore::Error) -> Response {
    let code = match err.code {
        Code::Range => QueryErrorCode::Range,
        Code::Page => QueryErrorCode::Page,
        Code::Limit => QueryErrorCode::Limit,
    };
    let body = QueryError {
        code,
        message: err.message.clone(),
    };
    (StatusCode::UNPROCESSABLE_ENTITY, Json(body)).into_response()
}

fn result(answer: explore::Answer) -> QueryResult {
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
