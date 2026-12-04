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
//!   when there are any, as Go wrote them. Give them in UTC: the offset is
//!   written as it is.
//! - Integers the contract leaves without a format are `isize` to utoipa,
//!   whatever their Rust type; ids and Unix times are `i64`.
//! - Maps are `BTreeMap`s, so keys are written sorted, as Go's maps were.
//! - Lists are never null: an empty one is `[]`.
//! - Request strings the contract leaves optional default to blank, which
//!   the handlers read as "not given", as Go did.

mod board;
mod common;
mod database;
mod deployments;
mod events;
mod explorer;
mod field;
mod github;
mod history;
mod integrations;
mod jump;
mod logs;
mod map;
mod observability;
mod projects;
mod schema;
mod servers;
mod services;
mod session;
mod settings;
mod tokens;

use utoipa::OpenApi;

pub use board::{
    AttentionItem, Board, BoardApp, BoardCell, BoardGroup, BoardPage, BoardProject, BoardServer,
    BoardView, GetBoardParams, GettingStarted,
};
pub use common::{ErrorBody, FormErrors, IdParams, NamedRef, StringMap};
pub use database::{
    ClickHouseHealth, ClickHouseTable, Database, DeleteHistoryInput, PostgresHealth, RetentionInput,
};
pub use deployments::{
    BuildLog, Deployment, DeploymentKind, DeploymentList, DeploymentStatus,
    ListRecentDeploymentsParams, RecentDeployment, RecentDeploymentList,
};
pub use events::{EventInfo, EventPage, ListEventsParams};
pub use explorer::{
    QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryInvalid, QueryRequest,
    QueryResult, QuerySource,
};
pub use field::Field;
pub use github::{
    GitHubBranchList, GitHubMode, GitHubRepo, GitHubRepoList, GitHubStatus,
    ListGitHubBranchesParams,
};
pub use history::{
    DeployMarker, HistoryError, HistoryErrorCode, HistoryInvalid, HistoryLine, HistoryPoint,
    HistoryRange, HistoryScope, HistorySeries, HistorySeriesParams, HistorySummary,
    HistorySummaryParams, HistoryTile, HistoryTop, HistoryTopParams, HistoryTopRow,
    HistoryUnavailable, HistoryUnit, SeriesBy, TileKey, TopBy,
};
pub use integrations::{
    DnsState, Integration, IntegrationDomain, IntegrationKeyParams, IntegrationList,
    IntegrationRemoved, IntegrationTunnel, IntegrationValue, Tone, ValueSource,
};
pub use jump::{JumpKind, JumpParams, JumpResult, JumpResults};
pub use logs::{LogPlacement, LogSource, LogStream, LogView};
pub use map::{GeoPoint, GetMapParams, MapHub, MapPath, MapSite, ServiceCount, WorldMap};
pub use observability::{CollectServer, CollectSource, Observability};
pub use projects::{LastDeploy, Project, ProjectDetail, ProjectInput, ProjectList};
pub use servers::{
    ListServersParams, LocationRequest, PlacementInfo, ServerDetail, ServerList, ServerSummary,
};
pub use services::{
    AutoDeployInput, DomainInput, DraftInput, RemoveServiceDomainParams, RestartPolicy,
    ServiceCreated, ServiceDetail, ServiceInput, ServiceRestart, ServiceSettings, ServiceSource,
    ServiceSummary, SourceKind, Variables,
};
pub use session::{FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User};
pub use settings::{AccountSettings, AccountSettingsRequest, Settings, UserSettingsRequest};
pub use tokens::{
    AgentTokenCreated, AgentTokenInfo, AgentTokenInput, AgentTokenList, JoinRole, JoinTokenCreated,
    JoinTokenInput,
};

/// Every schema and shared response of the contract, so the API document
/// carries them all, whether or not a route uses them yet. The API document
/// merges this in; the routes add the paths and their parameters.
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
        AccountSettings,
        AccountSettingsRequest,
        UserSettingsRequest,
        StringMap,
        BoardApp,
        BoardServer,
        BoardCell,
        BoardGroup,
        AttentionItem,
        Board,
        NamedRef,
        BoardProject,
        BoardPage,
        ServerSummary,
        ServerList,
        PlacementInfo,
        ServerDetail,
        LocationRequest,
        EventInfo,
        EventPage,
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
        Project,
        LastDeploy,
        ProjectList,
        ProjectInput,
        ProjectDetail,
        ServiceSummary,
        ServiceSource,
        ServiceRestart,
        ServiceSettings,
        ServiceInput,
        ServiceCreated,
        ServiceDetail,
        DraftInput,
        Variables,
        AutoDeployInput,
        Deployment,
        DeploymentList,
        BuildLog,
        GitHubStatus,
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
        QueryResult,
        QueryHistogram,
        QueryBucket,
        QueryError,
        HistoryError,
        HistoryPoint,
        HistoryUnit,
        HistoryLine,
        DeployMarker,
        HistorySeries,
        HistoryTile,
        HistorySummary,
        HistoryTopRow,
        HistoryTop,
        CollectSource,
        CollectServer,
        Observability,
        Database,
        PostgresHealth,
        ClickHouseHealth,
        ClickHouseTable,
        RetentionInput,
        DeleteHistoryInput,
        RecentDeployment,
        RecentDeploymentList,
    ),
    responses(HistoryUnavailable, HistoryInvalid, QueryInvalid),
))]
pub struct ModelDoc;
