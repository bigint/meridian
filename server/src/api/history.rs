//! Owned by server-obs: history's charts.
//!
//! - `GET /api/history/series` (historySeries)
//! - `GET /api/history/summary` (historySummary)
//! - `GET /api/history/top` (historyTop)
//!
//! Each answers 409 `E_HISTORY_OFF` while no ClickHouse is connected, 503
//! `E_HISTORY_UNAVAILABLE` while it isn't answering, and 422 `E_PARAM` with
//! a message for a parameter history can't use.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    HistoryError, HistoryErrorCode, HistoryInvalid, HistoryOff, HistorySeries, HistorySeriesParams,
    HistorySummary, HistorySummaryParams, HistoryTop, HistoryTopParams, HistoryUnavailable,
};
use super::{ApiError, AppState, Query, SignedIn};
use crate::clickhouse::{ClickHouseError, Client};
use crate::history::{self, ReadError, Scope, SeriesQuery};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(history_series))
        .routes(routes!(history_summary))
        .routes(routes!(history_top))
}

/// A history read that can't be answered, as the pages expect it.
#[derive(Debug)]
pub enum HistoryFailure {
    /// 409 `E_HISTORY_OFF`.
    Off,
    /// 503 `E_HISTORY_UNAVAILABLE`.
    Unavailable,
    /// 422 `E_PARAM` with what is wrong.
    Invalid(String),
    /// Anything else, such as a 500.
    Api(ApiError),
}

impl HistoryFailure {
    /// History can't be read at all now: off, or down.
    pub fn check(clickhouse: &Client) -> Result<(), Self> {
        if !clickhouse.connected() {
            Err(Self::Off)
        } else if !clickhouse.ready() {
            Err(Self::Unavailable)
        } else {
            Ok(())
        }
    }

    /// How a ClickHouse failure answers: off and down as such, a connection
    /// that went down meanwhile as down, anything else a 500.
    pub fn of(clickhouse: &Client, err: ClickHouseError) -> Self {
        match err.root() {
            ClickHouseError::NotConnected => Self::Off,
            ClickHouseError::Unavailable => Self::Unavailable,
            root if root.is_down() => Self::Unavailable,
            _ if clickhouse.connected() && !clickhouse.ready() => Self::Unavailable,
            _ => Self::Api(ApiError::internal(err)),
        }
    }

    fn read(clickhouse: &Client, err: ReadError) -> Self {
        match err {
            ReadError::Param(param) => Self::Invalid(param.message),
            ReadError::ClickHouse(err) => Self::of(clickhouse, err),
            ReadError::Store(_) if clickhouse.connected() && !clickhouse.ready() => {
                Self::Unavailable
            }
            ReadError::Store(err) => Self::Api(ApiError::internal(err)),
        }
    }
}

impl From<ApiError> for HistoryFailure {
    fn from(err: ApiError) -> Self {
        Self::Api(err)
    }
}

impl IntoResponse for HistoryFailure {
    fn into_response(self) -> Response {
        let (status, code, message) = match self {
            Self::Off => (StatusCode::CONFLICT, HistoryErrorCode::Off, None),
            Self::Unavailable => (
                StatusCode::SERVICE_UNAVAILABLE,
                HistoryErrorCode::Unavailable,
                None,
            ),
            Self::Invalid(message) => (
                StatusCode::UNPROCESSABLE_ENTITY,
                HistoryErrorCode::Param,
                Some(message),
            ),
            Self::Api(err) => return err.into_response(),
        };
        (status, Json(HistoryError { code, message })).into_response()
    }
}

/// The scope, or 422 for one that needs an id without it.
fn scope(scope: super::model::HistoryScope, id: Option<i64>) -> Result<Scope, HistoryFailure> {
    Scope::new(scope, id).map_err(|err| HistoryFailure::Invalid(err.message))
}

/// Stored metrics over a range, one line per metric (or per group with by)
#[utoipa::path(
    get,
    path = "/api/history/series",
    operation_id = "historySeries",
    params(HistorySeriesParams),
    responses(
        (status = 200, description = "The series. Times are Unix seconds.", body = HistorySeries),
        (status = 401, description = "Not signed in."),
        (status = 409, response = HistoryOff),
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_series(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistorySeriesParams>,
) -> Result<Json<HistorySeries>, HistoryFailure> {
    HistoryFailure::check(&state.clickhouse)?;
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
        .map_err(|err| HistoryFailure::read(&state.clickhouse, err))
}

/// Headline tiles over a range, each with the range before and a sparkline
#[utoipa::path(
    get,
    path = "/api/history/summary",
    operation_id = "historySummary",
    params(HistorySummaryParams),
    responses(
        (status = 200, description = "The tiles. Times are Unix seconds.", body = HistorySummary),
        (status = 401, description = "Not signed in."),
        (status = 409, response = HistoryOff),
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_summary(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistorySummaryParams>,
) -> Result<Json<HistorySummary>, HistoryFailure> {
    HistoryFailure::check(&state.clickhouse)?;
    let scope = scope(params.scope, params.id)?;
    history::summary(&state.clickhouse, &state.store, scope, params.range)
        .await
        .map(Json)
        .map_err(|err| HistoryFailure::read(&state.clickhouse, err))
}

/// The busiest paths, countries, statuses or clients over a range
#[utoipa::path(
    get,
    path = "/api/history/top",
    operation_id = "historyTop",
    params(HistoryTopParams),
    responses(
        (status = 200, description = "The rows, busiest first.", body = HistoryTop),
        (status = 401, description = "Not signed in."),
        (status = 409, response = HistoryOff),
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_top(
    State(state): State<AppState>,
    _: SignedIn,
    Query(params): Query<HistoryTopParams>,
) -> Result<Json<HistoryTop>, HistoryFailure> {
    HistoryFailure::check(&state.clickhouse)?;
    let scope = scope(params.scope, params.id)?;
    history::top(
        &state.clickhouse,
        &state.store,
        scope,
        params.range,
        params.by,
        params.limit,
    )
    .await
    .map(Json)
    .map_err(|err| HistoryFailure::read(&state.clickhouse, err))
}
