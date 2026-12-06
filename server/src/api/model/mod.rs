//! The API's contract: every request and response body, query and path the
//! web app uses, as Rust types that serde puts on the wire and utoipa writes
//! into `server/api/openapi.yaml`. The web app's `schema.d.ts` is generated
//! from that file, so a change here is a change the browser sees.
//!
//! How the types say what the contract says:
//!
//! - Doc comments on these types and their fields are the contract's
//!   descriptions, word for word: utoipa copies them into the schema. Notes
//!   for Rust readers are plain comments.
//! - A field that may be null is an `Option` marked `#[schema(required)]`:
//!   it is always written, as null when empty. A field that may be left out
//!   is an `Option` skipped when `None` and marked `nullable = false`, or a
//!   string skipped when blank.
//! - Times are RFC 3339 through `time`'s serde helpers, with nanoseconds
//!   when there are any. Give them in UTC: the offset is
//!   written as it is.
//! - Integers the contract leaves without a format are `isize` to utoipa,
//!   whatever their Rust type; Unix times are `i64`. Ids are UUIDs.
//! - Maps are `BTreeMap`s, so keys are written sorted.
//! - Lists are never null: an empty one is `[]`.
//! - Request strings the contract leaves optional default to blank, which
//!   the handlers read as "not given".

mod board;
mod common;
mod database;
mod deployments;
mod explorer;
mod field;
mod github;
mod history;
mod integrations;
mod jump;
mod logs;
mod map;
mod projects;
mod schema;
mod servers;
mod services;
mod session;
mod settings;
mod tokens;

use utoipa::OpenApi;

use crate::fleet::State as DriftState;
use crate::live::frames::{
    Batch as LogBatch, ContainerStats, Host as LiveHost, Line as LiveLine, Sourced,
    Stats as LiveStats,
};

pub use board::{
    AttentionItem, Board, BoardCell, BoardGroup, BoardPage, BoardServer, BoardService, BoardView,
    GetBoardParams, GettingStarted,
};
pub use common::{ErrorBody, FormErrors, IdParams, NamedRef, NotSignedIn, StringMap, Unreadable};
pub use database::{
    ClickHouseHealth, ClickHouseTable, Database, DeleteHistoryInput, PostgresHealth, RetentionInput,
};
pub use deployments::{
    BuildLog, Deployment, DeploymentKind, DeploymentList, DeploymentStatus,
    ListRecentDeploymentsParams, RecentDeployment, RecentDeploymentList,
};
pub use explorer::{
    QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryInvalid, QueryLevel,
    QueryRequest, QueryResult, QuerySource, QueryStatus, QueryStream,
};
pub use field::Field;
pub use github::{
    GitHubApp, GitHubAppInput, GitHubBranchList, GitHubInstallation, GitHubInstallationList,
    GitHubManifest, GitHubManifestInput, GitHubRepo, GitHubRepoList, GitHubStatus,
    GitHubWebhookInput, ListGitHubBranchesParams,
};
pub use history::{
    DeployMarker, HistoryError, HistoryErrorCode, HistoryInvalid, HistoryLine, HistoryPoint,
    HistoryRange, HistoryScope, HistorySeries, HistorySeriesParams, HistorySummary,
    HistorySummaryParams, HistoryTile, HistoryTop, HistoryTopParams, HistoryTopRow,
    HistoryUnavailable, HistoryUnit, HistoryWarning, SeriesBy, TileKey, TopBy,
};
pub use integrations::{
    DnsState, Integration, IntegrationDomain, IntegrationKeyParams, IntegrationList,
    IntegrationRemoved, IntegrationTunnel, IntegrationValue, Tone,
};
pub use jump::{JumpKind, JumpParams, JumpResult, JumpResults};
pub use logs::{LogContainers, LogPlacement, LogSource, LogStream, LogView};
pub use map::{GeoPoint, GetMapParams, MapHub, MapPath, MapSite, ServiceCount, WorldMap};
pub use projects::{LastDeploy, Project, ProjectDetail, ProjectInput, ProjectList, ProjectUpdate};
pub use servers::{
    ListServersParams, LocationRequest, LogShipping, PlacementInfo, ServerDetail, ServerList,
    ServerSummary,
};
pub use services::{
    AutoDeployInput, DomainInput, DraftInput, RegistryCredentials, RegistrySignIn,
    RemoveServiceDomainParams, RestartPolicy, ServiceCreated, ServiceDetail, ServiceInput,
    ServiceNodesInput, ServiceRestart, ServiceSettings, ServiceSource, ServiceSummary, SourceKind,
    Variables,
};
pub use session::{FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User};
pub use settings::{HubLocation, HubLocationRequest, Settings, UserSettingsRequest};
pub use tokens::{
    AgentTokenCreated, AgentTokenInfo, AgentTokenInput, AgentTokenList, JoinRole, JoinTokenCreated,
    JoinTokenInput,
};

/// Every schema and shared response of the contract, so the API document
/// carries them all, whether or not a route uses them yet: the live
/// stream's frame data (`live::frames`) among them, which no route
/// answers. The API document merges this in; the routes add the paths and
/// their parameters.
#[derive(OpenApi)]
#[openapi(components(
    schemas(
        User,
        SessionInfo,
        SignInRequest,
        JoinTokenInput,
        JoinTokenCreated,
        FirstRunRequest,
        FirstRunState,
        ErrorBody,
        FormErrors,
        Settings,
        HubLocation,
        HubLocationRequest,
        UserSettingsRequest,
        StringMap,
        BoardService,
        DriftState,
        BoardServer,
        BoardCell,
        BoardGroup,
        AttentionItem,
        Board,
        NamedRef,
        BoardPage,
        ServerSummary,
        ServerList,
        PlacementInfo,
        ServerDetail,
        LogShipping,
        LocationRequest,
        JumpResult,
        JumpResults,
        AgentTokenInfo,
        AgentTokenList,
        AgentTokenInput,
        AgentTokenCreated,
        GeoPoint,
        MapSite,
        MapPath,
        WorldMap,
        LogSource,
        LogView,
        LogContainers,
        Project,
        LastDeploy,
        ProjectList,
        ProjectInput,
        ProjectUpdate,
        ProjectDetail,
        ServiceSummary,
        ServiceSource,
        ServiceRestart,
        ServiceSettings,
        ServiceInput,
        RegistryCredentials,
        RegistrySignIn,
        ServiceCreated,
        ServiceDetail,
        DraftInput,
        Variables,
        AutoDeployInput,
        Deployment,
        DeploymentStatus,
        DeploymentList,
        BuildLog,
        GitHubStatus,
        GitHubApp,
        GitHubInstallation,
        GitHubInstallationList,
        GitHubManifestInput,
        GitHubManifest,
        GitHubAppInput,
        GitHubWebhookInput,
        GitHubRepo,
        GitHubRepoList,
        GitHubBranchList,
        Integration,
        IntegrationList,
        IntegrationTunnel,
        IntegrationDomain,
        IntegrationValue,
        IntegrationRemoved,
        DomainInput,
        GettingStarted,
        LogPlacement,
        MapHub,
        ServiceCount,
        QueryRequest,
        QueryLevel,
        QueryStatus,
        QueryStream,
        QueryResult,
        QueryHistogram,
        QueryBucket,
        QueryError,
        HistoryError,
        HistoryWarning,
        HistoryPoint,
        HistoryUnit,
        HistoryLine,
        DeployMarker,
        HistorySeries,
        HistoryTile,
        HistorySummary,
        HistoryTopRow,
        HistoryTop,
        Database,
        PostgresHealth,
        ClickHouseHealth,
        ClickHouseTable,
        RetentionInput,
        DeleteHistoryInput,
        RecentDeployment,
        RecentDeploymentList,
        LiveStats,
        LiveHost,
        ContainerStats,
        LiveLine,
        LogBatch,
        Sourced<'static>,
    ),
    responses(Unreadable, NotSignedIn, HistoryUnavailable, HistoryInvalid, QueryInvalid),
))]
pub struct ModelDoc;

/// How a label names an id in passing, as the web app does: its last 8 hex
/// digits. A v7 id leads with its time, so its head is shared by ids made
/// close together; its tail is random.
pub fn short_id(id: uuid::Uuid) -> String {
    let id = id.simple().to_string();
    id[id.len() - 8..].to_owned()
}
