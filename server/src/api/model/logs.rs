use serde::Serialize;
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

use super::common::{NamedRef, StringMap};

// A tone (0 to 7) stays the same while the set doesn't change.
#[derive(Debug, Clone, Serialize, TS)]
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

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum LogStream {
    Logs,
    Traffic,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct LogPlacement {
    pub id: Uuid,
    pub container_id: String,
    /// From the meridian.deployment label; null when the container has none.
    pub deployment_id: Option<Uuid>,
    pub name: String,
    pub state: Option<String>,
    pub health: Option<String>,
    pub image: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub started_at: Option<OffsetDateTime>,
    pub running: bool,
    pub server: NamedRef,
    pub service: Option<NamedRef>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct LogView {
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    /// Containers past the most one page reads at once.
    pub hidden: usize,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct PlacementLogView {
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    /// Keyed by the 12-character container id the proxy's request lines carry.
    pub targets: StringMap,
    pub placement: LogPlacement,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct TrafficView {
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    pub proxy_servers: usize,
}

// Hands out no grant, so the page's live refresh can read it freely.
#[derive(Debug, Clone, Serialize, TS)]
pub struct LogContainers {
    /// In the view's order.
    pub ids: Vec<Uuid>,
}
