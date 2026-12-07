//! How meridian-node names and labels the containers it runs, which the agent reads
//! back from Docker to tell Meridian's containers from the rest and file
//! their telemetry under the right service.

use uuid::Uuid;

/// The label holding a container's app: `svc-<service id>` for a service's.
pub const APP_LABEL: &str = "service";
/// The label holding the Meridian project id.
pub const PROJECT_ID_LABEL: &str = "meridian.project";
/// The label holding the Meridian service id.
pub const SERVICE_ID_LABEL: &str = "meridian.service";
/// The label holding the Meridian deployment id.
pub const DEPLOYMENT_ID_LABEL: &str = "meridian.deployment";
/// The label holding the image tag a container was made from: the version
/// the agent reports, which a renamed old container still carries.
pub const VERSION_LABEL: &str = "meridian.version";

/// The name of the proxy's container on every server.
pub const PROXY_NAME: &str = "meridian-proxy";
/// The label every proxy container carries, a hash of how meridian-node
/// made it: the agent tells the proxy by it, also the one that takes over
/// from it during an upgrade, which runs under another name until then.
pub const PROXY_LABEL: &str = "meridian.proxy.hash";
/// The network alias of the Cloudflare Tunnel connector's containers:
/// meridian-node runs them on the proxy's network, each named this plus a
/// hash of what it runs (two at once while one replaces the other), and the
/// proxy trusts its tunnel listener only from the addresses Docker's DNS
/// gives for this name. A container named this that meridian-node didn't
/// make keeps it from running a connector.
pub const CONNECTOR_NAME: &str = "cloudflared";

/// What every service's app name starts with; anything else on a server is
/// not a service's.
pub const APP_PREFIX: &str = "svc-";

/// The app name, and so the proxy service prefix, of service `id`.
pub fn app_name(id: Uuid) -> String {
    format!("{APP_PREFIX}{id}")
}

/// The service id an app name holds, when it is a service's.
pub fn service_of_app(app: &str) -> Option<Uuid> {
    app.strip_prefix(APP_PREFIX)?
        .parse()
        .ok()
        .filter(|id: &Uuid| !id.is_nil())
}

/// An app container's name, `<app>-<version>`.
pub fn container_name(app: &str, version: &str) -> String {
    format!("{app}-{version}")
}
