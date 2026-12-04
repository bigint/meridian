//! Owned by server-obs: history's state for the pages that show it.
//!
//! - `GET /api/observability` (getObservability)

use std::collections::BTreeMap;

use axum::Json;
use axum::extract::State;
use meridian_proto::agent::telemetry::SourceHealth;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{CollectServer, CollectSource, Observability};
use super::{ApiError, AppState, SignedIn};
use crate::{history, servers};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_observability))
}

/// Whether ClickHouse is answering, retention, and each server's collection
#[utoipa::path(
    get,
    path = "/api/observability",
    operation_id = "getObservability",
    responses(
        (status = 200, description = "The state.", body = Observability),
        (status = 401, description = "Not signed in."),
    )
)]
async fn get_observability(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<Json<Observability>, ApiError> {
    let retention = history::retention(&state.store).await?;
    let mut out = Observability {
        ready: state.clickhouse.ready(),
        event_days: retention.event_days,
        metrics_days: retention.metrics_days,
        servers: Vec::new(),
    };
    for server in servers::live(state.store.read()).await? {
        let health = server
            .collect_health
            .as_deref()
            .filter(|h| !h.is_empty())
            .map(serde_json::from_str::<BTreeMap<String, SourceHealth>>)
            .transpose()
            .unwrap_or_else(|err| {
                tracing::warn!(server_id = server.id, error = %err, "read a server's collection health");
                None
            })
            .unwrap_or_default();
        out.servers.push(CollectServer {
            server_id: server.id,
            name: server.name,
            reported_at: server.collect_reported_at,
            sources: health
                .into_iter()
                .map(|(source, h)| {
                    let source_health = CollectSource {
                        last_batch_at: h.last_batch_at,
                        rows_dropped_1h: i64::try_from(h.rows_dropped_1h).unwrap_or(i64::MAX),
                        last_error: Some(h.last_error).filter(|e| !e.is_empty()),
                    };
                    (source, source_health)
                })
                .collect(),
        });
    }
    Ok(Json(out))
}
