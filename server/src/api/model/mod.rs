mod board;
mod cloudflare;
mod common;
mod database;
mod deployments;
mod explorer;
mod field;
mod github;
mod history;
mod jump;
mod logs;
mod map;
mod projects;
mod servers;
mod services;
mod session;
mod settings;
mod tokens;

use utoipa::OpenApi;

use crate::live::frames::{
    Batch as LogBatch, ContainerStats, Host as LiveHost, Line as LiveLine, Sourced,
    Stats as LiveStats,
};

pub use board::{
    AttentionItem, Board, BoardCell, BoardPage, BoardServer, BoardService, GetBoardParams,
    GettingStarted, ServerBoard,
};
pub use cloudflare::{
    Cloudflare, CloudflareDomain, CloudflareRemoved, CloudflareToken, CloudflareTunnel, DnsState,
    Tone,
};
pub use common::{Created, IdParams, NamedRef, StringMap};
pub use database::{
    ClickHouseHealth, ClickHouseTable, Database, DeleteHistoryInput, PostgresHealth, RetentionInput,
};
pub use deployments::{
    BuildLog, Deployment, DeploymentList, ListRecentDeploymentsParams, RecentDeployment,
    RecentDeploymentList,
};
pub use explorer::{
    QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryLevel, QueryRequest, QueryResult,
    QuerySource, QueryStatus, QueryStream,
};
pub use field::Field;
pub use github::{
    GitHubApp, GitHubAppInput, GitHubBranchList, GitHubInstallation, GitHubInstallationList,
    GitHubRepo, GitHubRepoList, GitHubStatus, ListGitHubBranchesParams,
};
pub use history::{
    DeployMarker, HistoryError, HistoryErrorCode, HistoryLine, HistoryPoint, HistoryRange,
    HistoryScope, HistorySeries, HistorySeriesParams, HistorySummary, HistorySummaryParams,
    HistoryTile, HistoryTop, HistoryTopParams, HistoryTopRow, HistoryUnit, HistoryWarning,
    SeriesBy, TileKey, TopBy,
};
pub use jump::{JumpKind, JumpParams, JumpResult, JumpResults};
pub use logs::{
    LogContainers, LogPlacement, LogSource, LogStream, LogView, PlacementLogView, TrafficView,
};
pub use map::{GetMapParams, MapHub, MapPath, MapSite, WorldMap};
pub use projects::{
    LastDeploy, Project, ProjectDetail, ProjectInput, ProjectLinks, ProjectList, ProjectUpdate,
    ServiceLink,
};
pub use servers::{
    LocationRequest, LogShipping, PlacementInfo, ServerDetail, ServerList, ServerSummary,
};
pub use services::{
    DomainInput, DraftInput, RegistryCredentials, RegistrySignIn, RemoveServiceDomainParams,
    RestartPolicy, ServiceDetail, ServiceInput, ServiceNodesInput, ServiceSummary, Variables,
};
pub use session::{FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User};
pub use settings::{HubLocation, HubLocationRequest, Settings, UserSettingsRequest};
pub use tokens::{JoinRole, JoinTokenCreated, JoinTokenInput};

/// Schemas no route answers with: the live frames and the history and explorer error bodies.
#[derive(OpenApi)]
#[openapi(components(schemas(
    LiveStats,
    LiveHost,
    ContainerStats,
    LiveLine,
    LogBatch,
    Sourced<'static>,
    HistoryError,
    QueryError,
)))]
pub struct ModelDoc;

/// The last 8 hex digits: a v7 id leads with its time, so its tail is the random part.
pub fn short_id(id: uuid::Uuid) -> String {
    let id = id.simple().to_string();
    id[id.len() - 8..].to_owned()
}
