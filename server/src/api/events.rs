//! The audit trail's page: events newest first, fifty at a time, filtered by
//! action and by project.

use axum::Json;
use axum::extract::State;
use sqlx::types::Json as JsonColumn;
use time::OffsetDateTime;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{EventInfo, EventPage, ListEventsParams};
use super::{ApiError, AppState, Query};
use crate::events::Details;
use crate::words;

/// The page's size.
const PER_PAGE: i64 = 50;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(list_events))
}

/// An event as the page reads it, with its actor's name and email address.
#[derive(sqlx::FromRow)]
struct Row {
    id: i64,
    action: String,
    subject_type: Option<String>,
    subject_id: Option<i64>,
    details: JsonColumn<Details>,
    created_at: OffsetDateTime,
    actor_name: Option<String>,
    actor_email: Option<String>,
}

/// The audit trail, newest first, fifty a page
#[utoipa::path(
    get,
    path = "/api/events",
    operation_id = "listEvents",
    params(ListEventsParams),
    responses(
        (status = 200, description = "A page of events.", body = EventPage),
        (status = 401, description = "Not signed in."),
    )
)]
async fn list_events(
    State(state): State<AppState>,
    Query(params): Query<ListEventsParams>,
) -> Result<Json<EventPage>, ApiError> {
    let pattern = if params.action.is_empty() {
        String::new()
    } else {
        format!("{}%", escape_like(&params.action))
    };
    let project = params.project_id.unwrap_or(0);
    // Past the last page, however far, is the last page. The first page
    // needs no count.
    let mut page = params.page.unwrap_or(0).max(1);
    if page > 1 {
        let count = sqlx::query_scalar::<_, i64>(
            "SELECT COUNT(*) FROM events
            WHERE ($1 = '' OR events.action ILIKE $1 ESCAPE '!')
              AND ($2::bigint = 0
                OR (events.subject_type = 'Project' AND events.subject_id = $2)
                OR (events.subject_type = 'Service' AND events.subject_id IN (
                  SELECT services.id FROM services WHERE services.project_id = $2)))",
        )
        .bind(&pattern)
        .bind(project)
        .fetch_one(state.store.read())
        .await?;
        let last = ((count + PER_PAGE - 1) / PER_PAGE).max(1);
        page = page.min(last);
    }
    let limit = PER_PAGE + 1;
    let offset = (page - 1) * PER_PAGE;
    let rows = sqlx::query_as::<_, Row>(
        "SELECT events.id, events.action, events.subject_type, events.subject_id,
              events.details, events.created_at,
              users.name AS actor_name, users.email_address AS actor_email
            FROM events LEFT JOIN users ON users.id = events.actor_id
            WHERE ($1 = '' OR events.action ILIKE $1 ESCAPE '!')
              AND ($2::bigint = 0
                OR (events.subject_type = 'Project' AND events.subject_id = $2)
                OR (events.subject_type = 'Service' AND events.subject_id IN (
                  SELECT services.id FROM services WHERE services.project_id = $2)))
            ORDER BY events.created_at DESC, events.id DESC
            LIMIT $3 OFFSET $4",
    )
    .bind(&pattern)
    .bind(project)
    .bind(limit)
    .bind(offset)
    .fetch_all(state.store.read())
    .await?;

    let more = i64::try_from(rows.len()).is_ok_and(|n| n > PER_PAGE);
    let events = rows
        .into_iter()
        .take(usize::try_from(PER_PAGE).unwrap_or(usize::MAX))
        .map(|row| EventInfo {
            id: row.id,
            summary: summary(&row.action, &row.details),
            actor_name: actor_name(row.actor_name.as_deref(), row.actor_email.as_deref()),
            action: row.action,
            subject_type: row.subject_type,
            subject_id: row.subject_id,
            created_at: row.created_at,
        })
        .collect();
    Ok(Json(EventPage { events, page, more }))
}

/// Who asked for it: a person, or else Meridian itself.
fn actor_name(name: Option<&str>, email: Option<&str>) -> String {
    match (name, email) {
        (Some(name), _) if !name.trim().is_empty() => name.to_owned(),
        (_, Some(email)) => email.to_owned(),
        _ => "Meridian".to_owned(),
    }
}

/// The event's own summary, or its action made readable: `project.created`
/// reads "Project.created".
fn summary(action: &str, details: &Details) -> String {
    match details.get("summary").and_then(|s| s.as_str()) {
        Some(summary) if !summary.is_empty() => summary.to_owned(),
        _ => words::humanize(action.strip_suffix("_id").unwrap_or(action)),
    }
}

/// `text` with LIKE's wildcards escaped by the `!` the queries name as
/// ESCAPE.
pub fn escape_like(text: &str) -> String {
    let mut escaped = String::with_capacity(text.len());
    for c in text.chars() {
        if matches!(c, '!' | '%' | '_') {
            escaped.push('!');
        }
        escaped.push(c);
    }
    escaped
}
