use serde::Serialize;
use utoipa::ToSchema;
use uuid::Uuid;

use super::common::{NamedRef, StringMap};

// A tone (0 to 7) stays the same while the set doesn't change.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogSource {
    pub id: Uuid,
    /// As its agent reported it; stored log rows keep its first 12 characters as replica.
    pub container_id: String,
    pub label: String,
    pub server: String,
    /// Such as `web`; the container's own name when it runs no service.
    pub name: String,
    pub tone: usize,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum LogStream {
    Logs,
    Traffic,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogPlacement {
    pub id: Uuid,
    /// From the meridian.deployment label; null when the container has none.
    #[schema(required)]
    pub deployment_id: Option<Uuid>,
    pub name: String,
    #[schema(required)]
    pub state: Option<String>,
    pub running: bool,
    pub server: NamedRef,
    #[schema(required)]
    pub service: Option<NamedRef>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogView {
    #[schema(inline)]
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    /// Containers past the most one page reads at once.
    pub hidden: usize,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct PlacementLogView {
    #[schema(inline)]
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    /// Keyed by the 12-character container id the proxy's request lines carry.
    pub targets: StringMap,
    pub placement: LogPlacement,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct TrafficView {
    #[schema(inline)]
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    pub proxy_servers: usize,
}

// Hands out no grant, so the page's live refresh can read it freely.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogContainers {
    /// In the view's order.
    pub ids: Vec<Uuid>,
}
