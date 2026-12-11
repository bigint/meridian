use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::get;
use uuid::Uuid;

use super::model::{
    HistorySeries, HistorySeriesParams, HistorySummary, HistorySummaryParams, HistoryTop,
    HistoryTopParams, IdParams, ServerHeaviest, ServerHeaviestParams,
};
use super::{ApiError, AppState, Path, Query, SignedIn};
use crate::clickhouse::{ClickHouseError, Client};
use crate::history::{self, ReadError, Scope, SeriesQuery};

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/history/series", get(history_series))
        .route("/api/history/summary", get(history_summary))
        .route("/api/history/top", get(history_top))
        .route("/api/servers/{id}/heaviest", get(server_heaviest))
}

fn unavailable() -> ApiError {
    ApiError::unavailable("History isn't available: ClickHouse isn't answering.")
}

fn invalid(message: String) -> ApiError {
    ApiError::message(StatusCode::UNPROCESSABLE_ENTITY, message)
}

/// 503 while ClickHouse isn't answering.
pub fn check(clickhouse: &Client) -> Result<(), ApiError> {
    if clickhouse.ready() {
        Ok(())
    } else {
        Err(unavailable())
    }
}

/// A query that timed out doesn't mark ClickHouse down but can't be answered now either.
pub fn failed(clickhouse: &Client, err: ClickHouseError) -> ApiError {
    match err.root() {
        ClickHouseError::Unavailable | ClickHouseError::Timeout => unavailable(),
        root if root.is_down() => unavailable(),
        _ if !clickhouse.ready() => unavailable(),
        root => match root.limit() {
            Some(limit) => invalid(format!("{} Pick a shorter range.", limit.says())),
            None => ApiError::internal(err),
        },
    }
}

fn read_failed(clickhouse: &Client, err: ReadError) -> ApiError {
    match err {
        ReadError::Param(param) => invalid(param.message),
        ReadError::ClickHouse(err) => failed(clickhouse, err),
        ReadError::Store(_) if !clickhouse.ready() => unavailable(),
        ReadError::Store(err) => ApiError::internal(err),
    }
}

fn scope(scope: super::model::HistoryScope, id: Option<Uuid>) -> Result<Scope, ApiError> {
    Scope::new(scope, id).map_err(|err| invalid(err.message))
}

/// Stored metrics over a range, one line per metric (or per group with by)
async fn history_series(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistorySeriesParams>,
) -> Result<Json<HistorySeries>, ApiError> {
    check(&state.clickhouse)?;
    let metrics = params
        .metrics
        .split(',')
        .map(str::trim)
        .filter(|m| !m.is_empty())
        .map(str::to_owned)
        .collect();
    let query = SeriesQuery {
        scope: scope(params.scope, params.id)?,
        metrics,
        range: params.range,
        by: params.by,
    };
    history::series(&state.clickhouse, &state.store, query)
        .await
        .map(Json)
        .map_err(|err| read_failed(&state.clickhouse, err))
}

/// Headline tiles over a range, each with the range before
async fn history_summary(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistorySummaryParams>,
) -> Result<Json<HistorySummary>, ApiError> {
    check(&state.clickhouse)?;
    let scope = scope(params.scope, params.id)?;
    history::summary(&state.clickhouse, &state.store, scope, params.range)
        .await
        .map(Json)
        .map_err(|err| read_failed(&state.clickhouse, err))
}

/// The fleet's busiest services, countries or statuses over a range
async fn history_top(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistoryTopParams>,
) -> Result<Json<HistoryTop>, ApiError> {
    check(&state.clickhouse)?;
    history::top(
        &state.clickhouse,
        &state.store,
        params.range,
        params.by,
        params.limit,
    )
    .await
    .map(Json)
    .map_err(|err| read_failed(&state.clickhouse, err))
}

/// A server's unhealthy containers, then its heaviest running ones over a range
async fn server_heaviest(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    Query(params): Query<ServerHeaviestParams>,
) -> Result<Json<ServerHeaviest>, ApiError> {
    check(&state.clickhouse)?;
    history::heaviest(&state.clickhouse, &state.store, id, params.range, params.by)
        .await
        .map(Json)
        .map_err(|err| read_failed(&state.clickhouse, err))
}
