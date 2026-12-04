//! Making a service, reading it, and deleting it.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use sqlx::types::Json as Stored;

use super::convert::{changes, deployment_with_actor, settings_out, source_in};
use super::{MSG_BAD_NAME, MSG_NO_SERVICE, deployed, head, is_unique};
use crate::api::model::{
    ErrorBody, FormErrors, IdParams, NamedRef, ServiceCreated, ServiceDetail, ServiceInput,
};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, Kind, Request};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::service::{self, KIND_REPO, Settings, valid_name};
use crate::{servers, store};

/// Make a service and queue its first deployment
#[utoipa::path(
    post,
    path = "/api/projects/{id}/services",
    operation_id = "createService",
    params(IdParams),
    request_body = ServiceInput,
    responses(
        (status = 201, description = "Made.", body = ServiceCreated),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 422, description = "The form has problems.", body = FormErrors),
        (status = 502, description = "GitHub didn't answer.", body = ErrorBody),
    )
)]
pub(super) async fn create_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id: project_id }): Path<IdParams>,
    JsonBody(input): JsonBody<ServiceInput>,
) -> Result<Response, ApiError> {
    let project = sqlx::query_scalar::<_, i64>("SELECT id FROM projects WHERE id = $1")
        .bind(project_id)
        .fetch_optional(state.store.read())
        .await?;
    if project.is_none() {
        return Err(ApiError::message(StatusCode::NOT_FOUND, "No such project."));
    }
    let name = input.name.trim().to_owned();
    let source = source_in(input.source);
    let mut settings = Settings::defaults(&source.kind);
    settings.source = source;
    let mut invalid = FieldErrors::new();
    if !valid_name(&name) {
        invalid.add("name", MSG_BAD_NAME);
    }
    if let Err(problems) = settings.validate() {
        for problem in problems.0 {
            invalid.add("source", problem);
        }
    }
    invalid.into_result()?;

    let head = if settings.source.kind == KIND_REPO {
        let source = &settings.source;
        match head(&state, &source.repo, &source.branch).await {
            Ok(head) => head,
            Err(err) => {
                tracing::warn!(repo = source.repo, error = %err, "read a branch head");
                return Err(ApiError::message(StatusCode::BAD_GATEWAY, err.message));
            }
        }
    } else {
        deployments::Head::default()
    };

    let now = store::now();
    let mut tx = state.store.write().await?;
    let stored = Stored(&settings);
    let inserted = sqlx::query_scalar::<_, i64>(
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
    let service_id = match inserted {
        Ok(id) => id,
        Err(err) if is_unique(&err) => {
            return Err(FieldErrors::one("name", "is taken in this project").into());
        }
        Err(err) => return Err(err.into()),
    };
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
        actor: Some(user.id),
    };
    let d = deployments::queue_tx(&mut tx, state.vault.as_ref(), &request, now)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    deployed(&state, &d).await?;
    let created = ServiceCreated {
        id: service_id,
        deployment_id: d.id,
    };
    Ok((StatusCode::CREATED, Json(created)).into_response())
}

/// A service's settings, its draft, and what runs
#[utoipa::path(
    get,
    path = "/api/services/{id}",
    operation_id = "getService",
    params(IdParams),
    responses(
        (status = 200, description = "The service.", body = ServiceDetail),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
    )
)]
pub(super) async fn get_service(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ServiceDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let svc = service::get(&mut *conn, id)
        .await?
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE))?;
    let settings = settings_out(&svc.settings).map_err(ApiError::internal)?;
    let domains = service::domains(&mut *conn, svc.id).await?;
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
    if deployments::pending_variables(&mut conn, state.vault.as_ref(), &svc)
        .await
        .map_err(ApiError::internal)?
    {
        pending_changes += 1;
    }
    let active = match deployments::active(&mut *conn, svc.id).await? {
        Some(d) => Some(deployment_with_actor(&mut *conn, &d).await?),
        None => None,
    };
    let server = match svc.server_id {
        Some(server_id) => servers::get(&mut *conn, server_id)
            .await?
            .map(|s| NamedRef {
                id: s.id,
                name: s.name,
            }),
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
        active,
        auto_deploy_paused: svc.auto_deploy_paused_at.is_some(),
        domain: domains.first().cloned(),
        domains,
        server,
    }))
}

/// Delete a service; its unit is removed from its node
#[utoipa::path(
    delete,
    path = "/api/services/{id}",
    operation_id = "deleteService",
    params(IdParams),
    responses(
        (status = 204, description = "Deleted."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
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
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE))?;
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
