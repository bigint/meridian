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

use ts_rs::{Config, TS};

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
    BuildsRequest, EdgeRequest, HeaviestBy, HeavyContainer, LocationRequest, LogShipping,
    PlacementInfo, RegionInfo, RegionRequest, ServerDetail, ServerHeaviest, ServerHeaviestParams,
    ServerList, ServerSummary,
};
pub use services::{
    DomainInput, DraftInput, RegistryCredentials, RegistrySignIn, RemoveServiceDomainParams,
    RestartPolicy, ServiceDetail, ServiceInput, ServiceRegionsInput, ServiceSummary, Variables,
    VolumeDetail, VolumeInput, VolumeSummary,
};
pub use session::{FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User};
pub use settings::{HubLocation, HubLocationRequest, Settings, UserSettingsRequest};
pub use tokens::{JoinRole, JoinTokenCreated, JoinTokenInput};

/// The API's types as TypeScript, for the web app.
pub fn typescript() -> String {
    let cfg = Config::new().with_large_int("number");
    let mut decls = decls(&cfg);
    decls.sort();
    let mut out = String::from("// Made by `meridian types`; do not edit.\n");
    for decl in decls {
        out.push_str("\nexport ");
        out.push_str(&decl);
        out.push('\n');
    }
    out
}

macro_rules! decls {
    ($($t:ty),* $(,)?) => {
        fn decls(cfg: &Config) -> Vec<String> {
            vec![$(<$t as TS>::decl(cfg)),*]
        }
    };
}

decls! {
    AttentionItem, Board, BoardCell, BoardPage, BoardServer, BoardService, GetBoardParams,
    GettingStarted, ServerBoard,
    Cloudflare, CloudflareDomain, CloudflareRemoved, CloudflareToken, CloudflareTunnel, DnsState,
    Tone,
    Created, NamedRef, StringMap,
    ClickHouseHealth, ClickHouseTable, Database, DeleteHistoryInput, PostgresHealth,
    RetentionInput,
    BuildLog, Deployment, DeploymentList, ListRecentDeploymentsParams, RecentDeployment,
    RecentDeploymentList,
    QueryBucket, QueryError, QueryErrorCode, QueryHistogram, QueryLevel, QueryRequest, QueryResult,
    QuerySource, QueryStatus, QueryStream,
    GitHubApp, GitHubAppInput, GitHubBranchList, GitHubInstallation, GitHubInstallationList,
    GitHubRepo, GitHubRepoList, GitHubStatus,
    DeployMarker, HistoryError, HistoryErrorCode, HistoryLine, HistoryPoint, HistoryRange,
    HistoryScope, HistorySeries, HistorySeriesParams, HistorySummary, HistorySummaryParams,
    HistoryTile, HistoryTop, HistoryTopParams, HistoryTopRow, HistoryUnit, HistoryWarning,
    history::HistoryWarningCode, SeriesBy, TileKey, TopBy,
    JumpKind, JumpParams, JumpResult, JumpResults,
    LogContainers, LogPlacement, LogSource, LogStream, LogView, PlacementLogView, TrafficView,
    GetMapParams, MapHub, MapPath, MapSite, WorldMap,
    LastDeploy, Project, ProjectDetail, ProjectInput, ProjectLinks, ProjectList, ProjectUpdate,
    ServiceLink,
    BuildsRequest, EdgeRequest, HeaviestBy, HeavyContainer, LocationRequest, LogShipping, PlacementInfo,
    RegionInfo, RegionRequest, ServerDetail, ServerHeaviest, ServerHeaviestParams, ServerList,
    ServerSummary,
    DomainInput, DraftInput, RegistryCredentials, RegistrySignIn, RestartPolicy, ServiceDetail,
    ServiceInput, ServiceRegionsInput, ServiceSummary, Variables, VolumeDetail, VolumeInput,
    VolumeSummary,
    FirstRunRequest, FirstRunState, SessionInfo, SignInRequest, User,
    HubLocation, HubLocationRequest, Settings, UserSettingsRequest,
    JoinRole, JoinTokenCreated, JoinTokenInput,
    crate::deployments::Kind, crate::deployments::Status, crate::fleet::State,
    crate::service::Restart, crate::service::Settings, crate::service::Source,
    crate::service::SourceKind, crate::placement::Want,
    crate::live::frames::Batch, crate::live::frames::ContainerStats, crate::live::frames::Host,
    crate::live::frames::Line, crate::live::frames::Sourced<'static>,
    crate::live::frames::Stats,
    serde_json::Value,
}

/// The last 8 hex digits: a v7 id leads with its time, so its tail is the random part.
pub fn short_id(id: uuid::Uuid) -> String {
    let id = id.simple().to_string();
    id[id.len() - 8..].to_owned()
}
