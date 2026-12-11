use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::node::RegistryAuth;
use sqlx::types::Json as Stored;
use uuid::Uuid;

use super::convert::{changes, deployment_with_actor, source_in};
use super::registry::credentials_in;
use super::{
    MSG_BAD_NAME, Target, deployed, head, is_foreign_key, is_unique, pin_with, regions, volume,
};
use crate::api::github::github_failure;
use crate::api::model::{
    Created, IdParams, NamedRef, RegistrySignIn, ServiceDetail, ServiceInput, VolumeDetail,
};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, Kind};
use crate::form::FieldErrors;
use crate::placement::{self, Targets};
use crate::service::{self, Settings, SourceKind, valid_name};
use crate::store;

/// Make a service and queue its first deployment
pub(super) async fn create_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id: project_id }): Path<IdParams>,
    JsonBody(input): JsonBody<ServiceInput>,
) -> Result<Response, ApiError> {
    let project = sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(project_id)
        .fetch_optional(state.store.read())
        .await?;
    if project.is_none() {
        return Err(ApiError::not_found("project"));
    }
    let name = input.name.trim().to_owned();
    let source = source_in(input.source);
    let mut settings = Settings::defaults(source.kind);
    settings.source = source;
    if let Some(port) = input.port {
        settings.port = port;
    }
    let mut invalid = settings.validate().err().unwrap_or_default();
    if !valid_name(&name) {
        invalid.add("name", MSG_BAD_NAME);
    }
    invalid.into_result()?;
    // Credentials only mean something to an image someone else built.
    let auth = match input.registry {
        Some(registry) if settings.source.kind == SourceKind::Image => {
            Some(credentials_in(registry)?)
        }
        _ => None,
    };
    let target = first(&state, &settings, auth.as_ref()).await?;

    let now = store::now();
    let mut tx = state.store.write().await?;
    let stored = Stored(&settings);
    let inserted = sqlx::query_scalar::<_, Uuid>(
        "INSERT INTO services (project_id, name, settings, created_at, updated_at)
           VALUES ($1, $2, $3, $4, $5) RETURNING id",
    )
    .bind(project_id)
    .bind(&name)
    .bind(stored)
    .bind(now)
    .bind(now)
    .fetch_one(&mut *tx)
    .await;
    // The project was looked for before GitHub was asked: it may be gone since.
    let service_id = match inserted {
        Ok(id) => id,
        Err(err) if is_unique(&err) => {
            return Err(FieldErrors::one("name", "is taken in this project").into());
        }
        Err(err) if is_foreign_key(&err) => return Err(ApiError::not_found("project")),
        Err(err) => return Err(err.into()),
    };
    if let (Some(auth), Some(image)) = (&auth, settings.source.image()) {
        service::set_credentials(&mut *tx, &state.vault, service_id, image, auth, now)
            .await
            .map_err(ApiError::internal)?;
    }
    let request = target.request(service_id, Kind::Manual, user.id);
    let d = deployments::queue_tx(&mut tx, &state.vault, &request, now)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    deployed(&state, &d).await;
    let created = Created { id: service_id };
    Ok((StatusCode::CREATED, Json(created)).into_response())
}

/// The source is read before anything is made, so a missing or refused one makes no service.
async fn first(
    state: &AppState,
    settings: &Settings,
    auth: Option<&RegistryAuth>,
) -> Result<Target, ApiError> {
    let source = &settings.source;
    if let Some(image) = source.image() {
        return Ok(Target::Image(pin_with(state, image, auth).await?));
    }
    match head(state, source).await {
        Ok(head) => Ok(Target::Commit(head)),
        Err(err) => {
            tracing::warn!(repo = source.repo, error = %err, "read a branch head");
            Err(github_failure(err))
        }
    }
}

/// A service's settings, its draft, and what runs
pub(super) async fn get_service(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ServiceDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let svc = service::get(&mut *conn, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let settings = svc.settings.0.clone();
    let domains = service::domains(&mut *conn, svc.id).await?;
    let registry = service::registry_account(&mut *conn, svc.id)
        .await?
        .map(|(registry, username)| RegistrySignIn { registry, username });
    let variables_count =
        sqlx::query_scalar::<_, i64>("SELECT COUNT(*) FROM variables WHERE service_id = $1")
            .bind(svc.id)
            .fetch_one(&mut *conn)
            .await?;
    let mut pending_changes = 0;
    let draft = match &svc.draft {
        Some(draft) => {
            pending_changes = changes(&svc.settings, draft);
            Some(draft.0.clone())
        }
        None => None,
    };
    if svc.draft_regions.is_some() {
        pending_changes += 1;
    }
    let variables_changed = deployments::pending_variables(&mut conn, &state.vault, &svc)
        .await
        .map_err(ApiError::internal)?;
    if variables_changed {
        pending_changes += 1;
    }
    let active = match deployments::active(&mut *conn, svc.id).await? {
        Some(d) => Some(deployment_with_actor(&mut *conn, &d).await?),
        None => None,
    };
    let wants = placement::wants(&mut conn, svc.id).await?;
    let targets = Targets::of_service(&mut conn, svc.id).await?;
    let mut fleet = targets.fleet.clone();
    fleet.judge(state.store.presence(), state.started);
    let short = regions::short(&fleet, &wants, targets.of(svc.id));
    let nodes: Vec<NamedRef> = targets
        .of(svc.id)
        .iter()
        .filter_map(|id| targets.fleet.node(*id))
        .map(|n| NamedRef {
            id: n.id,
            name: n.name.clone(),
        })
        .collect();
    let volume = match &settings.volume_path {
        Some(path) => {
            let measured = volume::measured(&mut conn, &[svc.id])
                .await?
                .remove(&svc.id);
            Some(VolumeDetail {
                path: path.clone(),
                node: nodes.first().cloned(),
                used_bytes: measured.map(|(bytes, _)| bytes),
                measured_at: measured.map(|(_, at)| at),
            })
        }
        None => None,
    };
    Ok(Json(ServiceDetail {
        id: svc.id,
        name: svc.name,
        project: NamedRef {
            id: svc.project_id,
            name: svc.project_name,
        },
        variables_count,
        settings,
        draft,
        pending_changes,
        variables_changed,
        active,
        auto_deploy_paused: svc.auto_deploy_paused_at.is_some(),
        domains,
        registry,
        regions: wants,
        draft_regions: svc.draft_regions.map(|r| r.0),
        short,
        nodes,
        volume,
    }))
}

/// Delete a service; its unit is removed from its nodes
pub(super) async fn delete_service(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // Its volume, if it had one, goes too: every node deletes it.
    service::remember_deleted(&mut tx, &[svc.id], now).await?;
    sqlx::query("DELETE FROM services WHERE id = $1")
        .bind(svc.id)
        .execute(&mut *tx)
        .await?;
    tx.commit().await?;
    state.changed(state.service_topics(svc.id));
    Ok(StatusCode::NO_CONTENT)
}
