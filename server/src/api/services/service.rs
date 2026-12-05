//! Making a service, reading it, and deleting it.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::node::RegistryAuth;
use sqlx::types::Json as Stored;
use uuid::Uuid;

use super::convert::{changes, deployment_with_actor, settings_out, source_in};
use super::registry::{credentials_error, credentials_in};
use super::{MSG_BAD_NAME, MSG_NO_VAULT, deployed, head, is_foreign_key, is_unique, pin_with};
use crate::api::github::github_failure;
use crate::api::model::{
    ErrorBody, FormErrors, IdParams, NamedRef, RegistrySignIn, ServiceCreated, ServiceDetail,
    ServiceInput,
};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, Kind, Request};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::placement::Targets;
use crate::service::{self, KIND_IMAGE, Settings, valid_name};
use crate::store;

/// Make a service and queue its first deployment
#[utoipa::path(
    post,
    path = "/api/projects/{id}/services",
    operation_id = "createService",
    params(IdParams),
    request_body = ServiceInput,
    responses(
        (status = 201, description = "Made.", body = ServiceCreated),
        (status = 404, description = "No such project.", body = ErrorBody),
        (status = 422, description = "The form has problems, by field: name, repo, branch, root_dir, dockerfile_path, image, port, username or password.", body = FormErrors),
        (status = 409, description = "The branch isn't there, or the token can't read it; the image isn't there, or its registry refused; or registry credentials need MERIDIAN_SECRETS_KEY.", body = ErrorBody),
        (status = 503, description = "GitHub, or the image's registry, isn't connected or didn't answer.", body = ErrorBody),
    )
)]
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
    let mut settings = Settings::defaults(&source.kind);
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
        Some(registry) if settings.source.kind == KIND_IMAGE => Some(credentials_in(registry)?),
        _ => None,
    };
    let vault = match (&auth, state.vault.as_ref()) {
        (Some(_), None) => return Err(ApiError::message(StatusCode::CONFLICT, MSG_NO_VAULT)),
        (_, vault) => vault,
    };
    let (head, image) = first(&state, &settings, auth.as_ref()).await?;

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
    // The project was looked for before GitHub was asked: it may be gone
    // since.
    let service_id = match inserted {
        Ok(id) => id,
        Err(err) if is_unique(&err) => {
            return Err(FieldErrors::one("name", "is taken in this project").into());
        }
        Err(err) if is_foreign_key(&err) => return Err(ApiError::not_found("project")),
        Err(err) => return Err(err.into()),
    };
    if let (Some(auth), Some(vault)) = (&auth, vault) {
        service::set_credentials(
            &mut *tx,
            vault,
            service_id,
            &settings.source.image,
            auth,
            now,
        )
        .await
        .map_err(credentials_error)?;
    }
    events::record(
        &mut *tx,
        Event {
            action: "service.created",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: service_id,
            }),
            details: events::summary(format!("Made service {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    let request = Request {
        service_id,
        kind: Kind::Manual,
        sha: &head.sha,
        message: &head.message,
        image: &image,
        actor: Some(user.id),
    };
    let d = deployments::queue_tx(&mut tx, state.vault.as_ref(), &request, now)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    deployed(&state, &d).await;
    let created = ServiceCreated {
        id: service_id,
        deployment_id: d.id,
    };
    Ok((StatusCode::CREATED, Json(created)).into_response())
}

/// What a new service's first deployment runs: a repository's branch head,
/// or an image pinned to the digest its tag names now. Both are read before
/// anything is made: a branch, or an image, that isn't there, or that
/// GitHub or the registry refuses, makes no service.
async fn first(
    state: &AppState,
    settings: &Settings,
    auth: Option<&RegistryAuth>,
) -> Result<(deployments::Head, String), ApiError> {
    let source = &settings.source;
    if source.kind == KIND_IMAGE {
        let image = pin_with(state, &source.image, auth).await?;
        return Ok((deployments::Head::default(), image));
    }
    match head(state, &source.repo, &source.branch).await {
        Ok(head) => Ok((head, String::new())),
        Err(err) => {
            tracing::warn!(repo = source.repo, error = %err, "read a branch head");
            Err(github_failure(err))
        }
    }
}

/// A service's settings, its draft, and what runs
#[utoipa::path(
    get,
    path = "/api/services/{id}",
    operation_id = "getService",
    params(IdParams),
    responses(
        (status = 200, description = "The service.", body = ServiceDetail),
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn get_service(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ServiceDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let svc = service::get(&mut *conn, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let settings = settings_out(&svc.settings).map_err(ApiError::internal)?;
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
            Some(settings_out(draft).map_err(ApiError::internal)?)
        }
        None => None,
    };
    let variables_changed = deployments::pending_variables(&mut conn, state.vault.as_ref(), &svc)
        .await
        .map_err(ApiError::internal)?;
    if variables_changed {
        pending_changes += 1;
    }
    let active = match deployments::active(&mut *conn, svc.id).await? {
        Some(d) => Some(deployment_with_actor(&mut *conn, &d).await?),
        None => None,
    };
    let targets = Targets::of_service(&mut conn, svc.id).await?;
    let nodes = targets
        .of(svc.id)
        .iter()
        .filter_map(|id| targets.fleet.node(*id))
        .map(|n| NamedRef {
            id: n.id,
            name: n.name.clone(),
        })
        .collect();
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
        domain: domains.first().cloned(),
        domains,
        registry,
        nodes,
    }))
}

/// Delete a service; its unit is removed from its nodes
#[utoipa::path(
    delete,
    path = "/api/services/{id}",
    operation_id = "deleteService",
    params(IdParams),
    responses(
        (status = 204, description = "Deleted."),
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn delete_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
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
    events::record(
        &mut *tx,
        Event {
            action: "service.deleted",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details: events::summary(format!(
                "Deleted service {} of {}",
                svc.name, svc.project_name
            )),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
