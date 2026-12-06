//! Meridian's HTTP surface: the JSON API the frontend calls, the agents'
//! endpoints, `/up`, `/live`, and everything else proxied to Next.js.
//!
//! # Words
//!
//! - A *server* is a machine Meridian knows, joined with a join token. It
//!   has one or more roles.
//! - *node* and *builder* are roles, and the programs that play them:
//!   `meridian-node` runs services' containers, `meridian-builder` builds
//!   their images. (`control` is the server Meridian itself runs on.)
//! - The *agent* is the part of `meridian-node` that reports what a server
//!   runs (`/agent/*`); an agent token lets one report without joining.
//! - A *service* is what a person deploys: a repository's branch or an
//!   image, with its settings and variables, in a project. (`fleet` and the
//!   wire call a service's container an app.)
//! - A *deployment* is one attempt to run a service as it was set then:
//!   built, placed on a node, active, then superseded or failed.
//!
//! # Adding routes
//!
//! Each owner has a file here (or a module for `/agent/*`) with a
//! `routes()` that [`documented`] or [`undocumented`] merges. An `/api` route
//! is a handler with `#[utoipa::path(...)]` (the operation id and summary as
//! `server/api/openapi.yaml` has them; a handler's doc comment becomes the
//! summary, so keep it to that line) added with
//! `OpenApiRouter::new().routes(routes!(handler))`; its schemas come from
//! `api::model`. A handler documents its own answers; [`openapi`] adds the
//! ones every route shares: 400 (`Unreadable`) where there is a parameter or
//! a body to read, and 401 (`NotSignedIn`) where the gate asks for a
//! session. Each module's operations carry its tag. Handlers take
//! [`AppState`] and the extractors in [`extract`] ([`SignedIn`],
//! [`JsonBody`], [`Path`], [`Query`], [`ClientIp`]) and return
//! `Result<_, ApiError>`. `/agent/*` and `/live` routes are plain axum
//! routes, outside `openapi.yaml`.
//!
//! # Routes and owners
//!
//! | Route | Operation | Module | Owner |
//! |---|---|---|---|
//! | `GET /up` | getUp | `api::up` | server-base |
//! | `GET /api/session` | getSession | `api::session` | server-core |
//! | `POST /api/session` | signIn | `api::session` | server-core |
//! | `DELETE /api/session` | signOut | `api::session` | server-core |
//! | `GET /api/setup` | getFirstRun | `api::session` | server-core |
//! | `POST /api/setup` | createFirstUser | `api::session` | server-core |
//! | `GET /api/settings` | getSettings | `api::settings` | server-core |
//! | `PUT /api/settings/location` | updateHubLocation | `api::settings` | server-core |
//! | `PUT /api/settings/user` | updateUserSettings | `api::settings` | server-core |
//! | `GET /api/jump` | jump | `api::jump` | server-core |
//! | `GET /api/board` | getBoard | `api::board` | server-fleet |
//! | `GET /api/map` | getMap | `api::worldmap` | server-fleet |
//! | `GET /api/servers` | listServers | `api::servers` | server-fleet |
//! | `GET /api/servers/{id}` | getServer | `api::servers` | server-fleet |
//! | `PUT /api/servers/{id}/location` | updateServerLocation | `api::servers` | server-fleet |
//! | `GET /api/deployments` | listRecentDeployments | `api::servers` | server-fleet |
//! | `DELETE /api/servers/{id}` | deleteServer | `api::jointokens` | server-fleet |
//! | `POST /api/join-tokens` | createJoinToken | `api::jointokens` | server-fleet |
//! | `GET /api/agent-tokens` | listAgentTokens | `api::agenttokens` | server-fleet |
//! | `POST /api/agent-tokens` | createAgentToken | `api::agenttokens` | server-fleet |
//! | `DELETE /api/agent-tokens/{id}` | revokeAgentToken | `api::agenttokens` | server-fleet |
//! | `GET /api/services/{id}/logs` | serviceLogs | `api::logs` | server-obs |
//! | `GET /api/placements/{id}/logs` | placementLogs | `api::logs` | server-obs |
//! | `GET /api/projects/{id}/logs` | projectLogs | `api::logs` | server-obs |
//! | `GET /api/traffic` | fleetTraffic | `api::logs` | server-obs |
//! | `GET /api/history/series` | historySeries | `api::history` | server-obs |
//! | `GET /api/history/summary` | historySummary | `api::history` | server-obs |
//! | `GET /api/history/top` | historyTop | `api::history` | server-obs |
//! | `GET /api/database` | getDatabase | `api::database` | server-obs |
//! | `PUT /api/database/retention` | updateRetention | `api::database` | server-obs |
//! | `DELETE /api/database/history` | deleteHistory | `api::database` | server-obs |
//! | `GET /api/github` | getGitHub | `api::github` | server-deploy |
//! | `POST /api/github/manifest` | createGitHubManifest | `api::github` | server-deploy |
//! | `POST /api/github/app` | createGitHubApp | `api::github` | server-deploy |
//! | `DELETE /api/github/app` | deleteGitHubApp | `api::github` | server-deploy |
//! | `PUT /api/github/app/webhook` | updateGitHubWebhook | `api::github` | server-deploy |
//! | `GET /api/github/installations` | listGitHubInstallations | `api::github` | server-deploy |
//! | `GET /api/github/repos` | listGitHubRepos | `api::github` | server-deploy |
//! | `GET /api/github/repos/{owner}/{repo}/branches` | listGitHubBranches | `api::github` | server-deploy |
//! | `GET /api/projects` | listProjects | `api::projects` | server-deploy |
//! | `POST /api/projects` | createProject | `api::projects` | server-deploy |
//! | `GET /api/projects/{id}` | getProject | `api::projects` | server-deploy |
//! | `PATCH /api/projects/{id}` | updateProject | `api::projects` | server-deploy |
//! | `DELETE /api/projects/{id}` | deleteProject | `api::projects` | server-deploy |
//! | `POST /api/projects/{id}/services` | createService | `api::services` | server-deploy |
//! | `GET /api/services/{id}` | getService | `api::services` | server-deploy |
//! | `DELETE /api/services/{id}` | deleteService | `api::services` | server-deploy |
//! | `PATCH /api/services/{id}/draft` | updateServiceDraft | `api::services` | server-deploy |
//! | `DELETE /api/services/{id}/draft` | discardServiceDraft | `api::services` | server-deploy |
//! | `POST /api/services/{id}/apply` | applyService | `api::services` | server-deploy |
//! | `POST /api/services/{id}/redeploy` | redeployService | `api::services` | server-deploy |
//! | `GET /api/services/{id}/variables` | getServiceVariables | `api::services` | server-deploy |
//! | `PUT /api/services/{id}/variables` | putServiceVariables | `api::services` | server-deploy |
//! | `GET /api/services/{id}/deployments` | listServiceDeployments | `api::services` | server-deploy |
//! | `POST /api/services/{id}/auto-deploy` | setServiceAutoDeploy | `api::services` | server-deploy |
//! | `POST /api/deployments/{id}/rollback` | rollbackDeployment | `api::services` | server-deploy |
//! | `POST /api/deployments/{id}/cancel` | cancelDeployment | `api::services` | server-deploy |
//! | `GET /api/deployments/{id}/build-log` | getBuildLog | `api::services` | server-deploy |
//! | `POST /api/services/{id}/domains` | addServiceDomain | `api::domains` | server-deploy |
//! | `DELETE /api/services/{id}/domains/{name}` | removeServiceDomain | `api::domains` | server-deploy |
//! | `GET /api/integrations` | listIntegrations | `api::integrations` | server-cloudflare |
//! | `PUT /api/integrations/{key}` | setIntegration | `api::integrations` | server-cloudflare |
//! | `DELETE /api/integrations/{key}` | deleteIntegration | `api::integrations` | server-cloudflare |
//! | `POST /api/query` | runFleetQuery | `api::query` | server-explore |
//! | `POST /api/projects/{id}/query` | runProjectQuery | `api::query` | server-explore |
//! | `GET /live` | (WebSocket) | `live` | server-live |
//! | `GET /agent/live` | (WebSocket) | `live` | server-live |
//! | `POST /agent/snapshots` | | `ingest` | server-live |
//! | `POST /agent/join` | | `join` | server-live |
//! | `GET /agent/desired` | | `desired` | server-deploy |
//! | `POST /agent/reports` | | `desired` | server-deploy |
//! | `POST /agent/builds/claim` | | `buildjobs` | server-deploy |
//! | `GET /agent/builds/{id}/source` | | `buildjobs` | server-deploy |
//! | `POST /agent/builds/{id}/log` | | `buildjobs` | server-deploy |
//! | `POST /agent/builds/{id}/finish` | | `buildjobs` | server-deploy |
//! | `POST /agent/telemetry` | | `telemetry` | server-obs |
//! | `POST /hooks/github` | | `github` | server-deploy |
//! | anything else | | `web::serve` | server-core |
//!
//! Under `/api/`, an unknown path or a method a path doesn't serve is 404
//! `{"error":"Not found."}` (after the gate, so signed out it is 401
//! first). Anywhere else they go to Next.js.

pub mod agenttokens;
pub mod board;
pub mod database;
pub mod domains;
pub mod error;
pub mod extract;
pub mod gate;
pub mod github;
pub mod history;
pub mod integrations;
pub mod jointokens;
pub mod jump;
pub mod logs;
pub mod model;
pub mod projects;
pub mod query;
pub mod servers;
pub mod services;
pub mod session;
pub mod settings;
pub mod state;
pub mod up;
pub mod worldmap;

use axum::Router;
use axum::extract::{Request, State};
use axum::http::{Method, StatusCode};
use axum::middleware::{from_fn, from_fn_with_state};
use axum::response::{IntoResponse, Response};
use utoipa::OpenApi as _;
use utoipa::openapi::path::Operation;
use utoipa::openapi::{InfoBuilder, OpenApi, Ref, RefOr};
use utoipa_axum::router::OpenApiRouter;

pub use self::error::ApiError;
use self::extract::{ClientIp, JsonBody, Path, Query, SignedIn};
pub use self::state::AppState;
use crate::{buildjobs, desired, ingest, join, live, telemetry, web};

/// The document's header. The paths come from the routers, the schemas from
/// `model::ModelDoc`.
#[derive(utoipa::OpenApi)]
#[openapi()]
struct ApiDoc;

/// The routes in `openapi.yaml`: `/up` and `/api/*`, each module's under
/// its tag.
pub fn documented() -> OpenApiRouter<AppState> {
    OpenApiRouter::with_openapi(ApiDoc::openapi())
        .merge(tagged("Health", up::routes()))
        .merge(tagged("Session", session::routes()))
        .merge(tagged("Settings", settings::routes()))
        .merge(tagged("Search", jump::routes()))
        .merge(tagged("Fleet", board::routes()))
        .merge(tagged("Fleet", worldmap::routes()))
        .merge(tagged("Servers", servers::routes()))
        .merge(tagged("Servers", jointokens::routes()))
        .merge(tagged("Agents", agenttokens::routes()))
        .merge(tagged("Logs", logs::routes()))
        .merge(tagged("History", history::routes()))
        .merge(tagged("Database", database::routes()))
        .merge(tagged("GitHub", github::routes()))
        .merge(tagged("Projects", projects::routes()))
        .merge(tagged("Services", services::routes()))
        .merge(tagged("Services", domains::routes()))
        .merge(tagged("Integrations", integrations::routes()))
        .merge(tagged("Query", query::routes()))
}

/// `routes` with each operation under `tag`.
fn tagged(tag: &str, mut routes: OpenApiRouter<AppState>) -> OpenApiRouter<AppState> {
    for (_, _, operation) in operations(routes.get_openapi_mut()) {
        operation.tags = Some(vec![tag.to_owned()]);
    }
    routes
}

/// Every operation of a document, with its path and method.
fn operations(doc: &mut OpenApi) -> impl Iterator<Item = (&str, Method, &mut Operation)> {
    doc.paths.paths.iter_mut().flat_map(|(path, item)| {
        [
            (Method::GET, &mut item.get),
            (Method::PUT, &mut item.put),
            (Method::POST, &mut item.post),
            (Method::DELETE, &mut item.delete),
            (Method::PATCH, &mut item.patch),
        ]
        .into_iter()
        .filter_map(move |(method, operation)| Some((path.as_str(), method, operation.as_mut()?)))
    })
}

/// The routes outside the document: `/live`, and the agents' `/agent/*`.
pub fn undocumented() -> Router<AppState> {
    Router::new()
        .merge(live::routes())
        .merge(ingest::routes())
        .merge(join::routes())
        .merge(desired::routes())
        .merge(buildjobs::routes())
        .merge(telemetry::routes())
        .merge(crate::github::routes())
}

/// The document `meridian openapi` prints and `server/api/openapi.yaml`
/// keeps.
pub fn openapi() -> OpenApi {
    let (_, mut doc) = documented().split_for_parts();
    doc.merge(model::ModelDoc::openapi());
    doc.info = InfoBuilder::new().title("Meridian").version("1").build();
    for (path, method, operation) in operations(&mut doc) {
        shared_answers(operation, &method, path);
    }
    doc
}

/// Adds the answers an operation shares with others, unless it documents
/// its own: 400 where the extractors read a parameter or a body, 401 where
/// the gate asks for a session. History reads its parameters itself, and
/// answers one it can't read with its own 422.
fn shared_answers(operation: &mut Operation, method: &Method, path: &str) {
    let own_params = operation.responses.responses.get("422").is_some_and(
        |answer| matches!(answer, RefOr::Ref(r) if *r == Ref::from_response_name("HistoryInvalid")),
    );
    let reads = !own_params
        && (operation.request_body.is_some()
            || operation.parameters.as_ref().is_some_and(|p| !p.is_empty()));
    let gated = path.starts_with("/api/") && !gate::is_public(method, path);
    let responses = &mut operation.responses.responses;
    for (status, shared, applies) in [("400", "Unreadable", reads), ("401", "NotSignedIn", gated)] {
        if applies && !responses.contains_key(status) {
            responses.insert(
                status.to_owned(),
                RefOr::Ref(Ref::from_response_name(shared)),
            );
        }
    }
}

/// The whole HTTP surface, wrapped in the middleware.
pub fn router(state: &AppState) -> Router {
    let (documented, _) = documented().split_for_parts();
    let app = documented
        .merge(undocumented())
        // Both after every route is in: they apply to the routes so far.
        .method_not_allowed_fallback(wrong_method)
        .fallback(unrouted)
        .layer(from_fn(error::log_failures))
        .layer(from_fn_with_state(state.clone(), gate::authenticate))
        .with_state(state.clone());
    crate::middleware::layer(app, state)
}

/// A known path asked with a method it doesn't take: 405 for the agents'
/// routes; elsewhere the same as an unknown path.
async fn wrong_method(state: State<AppState>, request: Request) -> Response {
    if request.uri().path().starts_with("/agent/") {
        ApiError::message(StatusCode::METHOD_NOT_ALLOWED, error::MSG_WRONG_METHOD).into_response()
    } else {
        unrouted(state, request).await
    }
}

/// A request no route took: 404 under `/api/`, else the web app's.
async fn unrouted(state: State<AppState>, request: Request) -> Response {
    if request.uri().path().starts_with("/api/") {
        ApiError::NotFound.into_response()
    } else {
        web::serve(state, request).await
    }
}
