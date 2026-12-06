//! Owned by server-obs: history's charts.
//!
//! - `GET /api/history/series` (historySeries)
//! - `GET /api/history/summary` (historySummary)
//! - `GET /api/history/top` (historyTop)
//!
//! Each answers 503 `E_HISTORY_UNAVAILABLE` while ClickHouse isn't
//! answering, and 422 `E_PARAM` with a message for a parameter history can't
//! use, one it can't read among them (where other routes answer 400), or a
//! range too long for ClickHouse's read limits.

use axum::Json;
use axum::extract::{FromRequestParts, State};
use axum::http::StatusCode;
use axum::http::request::Parts;
use axum::response::{IntoResponse, Response};
use serde::de::DeserializeOwned;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;
use uuid::Uuid;

use super::model::{
    HistoryError, HistoryErrorCode, HistoryInvalid, HistorySeries, HistorySeriesParams,
    HistorySummary, HistorySummaryParams, HistoryTop, HistoryTopParams, HistoryUnavailable,
};
use super::{ApiError, AppState, SignedIn};
use crate::clickhouse::{ClickHouseError, Client};
use crate::history::{self, ReadError, Scope, SeriesQuery};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(history_series))
        .routes(routes!(history_summary))
        .routes(routes!(history_top))
}

/// What a 503 `E_HISTORY_UNAVAILABLE` says.
const MSG_UNAVAILABLE: &str = "History isn't available: ClickHouse isn't answering.";

/// A history read that can't be answered, as the pages expect it.
#[derive(Debug)]
pub enum HistoryFailure {
    /// 503 `E_HISTORY_UNAVAILABLE`.
    Unavailable,
    /// 422 `E_PARAM` with what is wrong.
    Invalid(String),
    /// Anything else, such as a 500.
    Api(ApiError),
}

impl HistoryFailure {
    /// History can't be read now: ClickHouse is down.
    pub fn check(clickhouse: &Client) -> Result<(), Self> {
        if clickhouse.ready() {
            Ok(())
        } else {
            Err(Self::Unavailable)
        }
    }

    /// How a ClickHouse failure answers: down as such, including when it
    /// went down meanwhile, or a query that got no answer in time (which
    /// doesn't mark ClickHouse down, but can't be answered now either); a
    /// read too big for ClickHouse's limits a 422 that says to ask for less;
    /// anything else a 500.
    pub fn of(clickhouse: &Client, err: ClickHouseError) -> Self {
        match err.root() {
            ClickHouseError::Unavailable | ClickHouseError::Timeout(_) => Self::Unavailable,
            root if root.is_down() => Self::Unavailable,
            _ if !clickhouse.ready() => Self::Unavailable,
            root => match root.limit() {
                Some(limit) => Self::Invalid(format!("{} Pick a shorter range.", limit.says())),
                None => Self::Api(ApiError::internal(err)),
            },
        }
    }

    fn read(clickhouse: &Client, err: ReadError) -> Self {
        match err {
            ReadError::Param(param) => Self::Invalid(param.message),
            ReadError::ClickHouse(err) => Self::of(clickhouse, err),
            ReadError::Store(_) if !clickhouse.ready() => Self::Unavailable,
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
            Self::Unavailable => (
                StatusCode::SERVICE_UNAVAILABLE,
                HistoryErrorCode::Unavailable,
                MSG_UNAVAILABLE.to_owned(),
            ),
            Self::Invalid(message) => (
                StatusCode::UNPROCESSABLE_ENTITY,
                HistoryErrorCode::Param,
                message,
            ),
            Self::Api(err) => return err.into_response(),
        };
        (status, Json(HistoryError { code, message })).into_response()
    }
}

/// A history route's query parameters: one it can't read is 422 `E_PARAM`,
/// as any other wrong parameter is.
pub struct Params<T>(pub T);

impl<S: Send + Sync, T: DeserializeOwned> FromRequestParts<S> for Params<T> {
    type Rejection = HistoryFailure;

    async fn from_request_parts(parts: &mut Parts, state: &S) -> Result<Self, Self::Rejection> {
        <axum::extract::Query<T> as FromRequestParts<S>>::from_request_parts(parts, state)
            .await
            .map(|axum::extract::Query(value)| Self(value))
            .map_err(|err| HistoryFailure::Invalid(err.body_text()))
    }
}

/// The scope, or 422 for one that needs an id without it.
fn scope(scope: super::model::HistoryScope, id: Option<Uuid>) -> Result<Scope, HistoryFailure> {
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
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_series(
    State(state): State<AppState>,
    _: SignedIn,
    Params(params): Params<HistorySeriesParams>,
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
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_summary(
    State(state): State<AppState>,
    _: SignedIn,
    Params(params): Params<HistorySummaryParams>,
) -> Result<Json<HistorySummary>, HistoryFailure> {
    HistoryFailure::check(&state.clickhouse)?;
    let scope = scope(params.scope, params.id)?;
    history::summary(&state.clickhouse, &state.store, scope, params.range)
        .await
        .map(Json)
        .map_err(|err| HistoryFailure::read(&state.clickhouse, err))
}

/// The busiest services, countries, statuses or clients over a range
#[utoipa::path(
    get,
    path = "/api/history/top",
    operation_id = "historyTop",
    params(HistoryTopParams),
    responses(
        (status = 200, description = "The rows, busiest first.", body = HistoryTop),
        (status = 422, response = HistoryInvalid),
        (status = 503, response = HistoryUnavailable),
    )
)]
async fn history_top(
    State(state): State<AppState>,
    _: SignedIn,
    Params(params): Params<HistoryTopParams>,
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
