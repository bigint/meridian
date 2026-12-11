use axum::extract::State;
use axum::http::StatusCode;
use sqlx::PgConnection;
use sqlx::types::Json;
use uuid::Uuid;

use crate::api::model::{IdParams, ServiceRegionsInput};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::placement::{Fleet, Want, wants};
use crate::{regions, servers, service, store};

pub(super) const MSG_VOLUME_ONE_REGION: &str =
    "A service with a volume runs one copy in one region: its data lives there.";

/// "1 server", "2 servers".
fn servers_count(n: usize) -> String {
    if n == 1 {
        "1 server".to_owned()
    } else {
        format!("{n} servers")
    }
}

/// How many copies these regions run in all.
pub(super) fn copies(wants: &[Want]) -> u32 {
    wants.iter().map(|w| w.count).sum()
}

/// Stage the regions a service runs in and its copies in each; nothing moves until they are applied
pub(super) async fn put_service_regions(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ServiceRegionsInput>,
) -> Result<StatusCode, ApiError> {
    let mut next = input.regions;
    next.retain(|w| w.count > 0);
    next.sort_by(|a, b| a.region.cmp(&b.region));
    next.dedup_by(|a, b| a.region == b.region);
    if next.is_empty() {
        return Err(FieldErrors::one("regions", "Pick at least one region.").into());
    }
    if next.iter().any(|w| regions::get(&w.region).is_none()) {
        return Err(FieldErrors::one("regions", "Pick a region from the list.").into());
    }
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let live = servers::live_nodes(&mut *tx).await?;
    let stored = wants(&mut tx, id).await?;
    for want in &next {
        // A count it already has stays, even when the region is short.
        let kept = stored
            .iter()
            .find(|s| s.region == want.region)
            .map_or(0, |s| s.count);
        if want.count <= kept {
            continue;
        }
        let n = live
            .iter()
            .filter(|s| s.region() == Some(want.region.as_str()))
            .count();
        if want.count as usize > n {
            let message = format!("{} has {}.", want.region, servers_count(n));
            return Err(FieldErrors::one("regions", message).into());
        }
    }
    let with_volume =
        svc.settings.has_volume() || svc.draft.as_ref().is_some_and(|d| d.has_volume());
    if with_volume && copies(&next) > 1 {
        return Err(FieldErrors::one("regions", MSG_VOLUME_ONE_REGION).into());
    }
    // Regions the same as it is set to are no change.
    let staged = (wants(&mut tx, id).await? != next).then_some(next);
    set_draft_regions(&mut tx, id, staged.as_deref()).await?;
    tx.commit().await?;
    state.changed(state.service_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

pub(super) async fn set_draft_regions(
    conn: &mut PgConnection,
    service: Uuid,
    regions: Option<&[Want]>,
) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE services SET draft_regions = $1, updated_at = $2 WHERE id = $3")
        .bind(regions.map(Json))
        .bind(store::now())
        .bind(service)
        .execute(conn)
        .await
        .map(drop)
}

/// Each region with fewer live servers than its copies, and how many of them it runs.
pub(super) fn short(fleet: &Fleet, wants: &[Want], targets: &[Uuid]) -> Vec<String> {
    let in_region =
        |region: &str, id: &Uuid| fleet.node(*id).is_some_and(|n| n.region() == Some(region));
    wants
        .iter()
        .filter_map(|want| {
            let region = want.region.as_str();
            let n = fleet
                .nodes
                .iter()
                .filter(|s| s.region() == Some(region))
                .count();
            if n >= want.count as usize {
                return None;
            }
            let have = targets.iter().filter(|id| in_region(region, id)).count();
            Some(format!(
                "{region} runs {have} of {} copies: it has {}.",
                want.count,
                servers_count(n)
            ))
        })
        .collect()
}
