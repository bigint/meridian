//! The logs and traffic pages: what they stream, and the grant to stream it.

use serde::Serialize;
use utoipa::ToSchema;
use uuid::Uuid;

use super::common::{NamedRef, StringMap};

// One container the page merges: a short label that tells it apart, and a
// tone (0 to 7) that stays the same while the set doesn't change.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogSource {
    pub id: Uuid,
    /// The container's full id, as its agent reported it. Stored log rows keep its first 12 characters as replica.
    pub container_id: String,
    pub label: String,
    pub server: String,
    /// What it runs and where, such as `web on edge-1`: the service's name,
    /// or the container's own when it runs no service.
    pub title: String,
    /// The service it runs, if any.
    #[schema(required)]
    pub service_id: Option<Uuid>,
    #[schema(value_type = isize)]
    pub tone: usize,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum LogStream {
    Logs,
    Traffic,
}

// The container a one-container page is about.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogPlacement {
    pub id: Uuid,
    /// The deployment it runs, from the meridian.deployment label meridian-node sets; null when the container has none or its agent doesn't send it.
    #[schema(required)]
    pub deployment_id: Option<Uuid>,
    pub name: String,
    #[schema(required)]
    pub state: Option<String>,
    pub running: bool,
    pub server: NamedRef,
    /// The Meridian service it runs, if any.
    #[schema(required)]
    pub service: Option<NamedRef>,
}

// `targets` names, by the 12-character container id the proxy's request lines
// carry, the containers a proxy among the sources can send to.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogView {
    #[schema(inline)]
    pub stream: LogStream,
    pub grant: String,
    pub sources: Vec<LogSource>,
    pub targets: StringMap,
    /// The service a service's page is about.
    #[schema(required)]
    pub service: Option<NamedRef>,
    #[schema(required)]
    pub placement: Option<LogPlacement>,
    #[schema(value_type = isize)]
    pub servers_count: usize,
    #[schema(value_type = isize)]
    pub proxy_servers: usize,
    /// How many more containers the page is about than it streams: past
    /// the most one page reads at once, the rest are left out.
    #[schema(value_type = isize)]
    pub hidden: usize,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

// The containers a service's or a project's logs page streams now, the same
// ones its view would name if it were read again. Unlike the view it hands
// out no grant, so the page's live refresh reads it freely, and the page
// reads the view again only when these differ from the ones it streams.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogContainers {
    /// Their placement ids, in the view's order.
    pub ids: Vec<Uuid>,
}
