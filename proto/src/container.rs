//! How meridian-node names and labels the containers it runs, which the agent reads
//! back from Docker to tell Meridian's containers from the rest and file
//! their telemetry under the right service.

/// The label holding a container's app: `svc-<service id>` for a service's.
pub const APP_LABEL: &str = "service";
/// The label holding a container's role within its app: `web`.
pub const ROLE_LABEL: &str = "role";
/// The label holding the Meridian project id.
pub const PROJECT_ID_LABEL: &str = "meridian.project";
/// The label holding the Meridian service id.
pub const SERVICE_ID_LABEL: &str = "meridian.service";
/// The label holding the Meridian deployment id.
pub const DEPLOYMENT_ID_LABEL: &str = "meridian.deployment";

/// The name of the proxy's container on every server.
pub const PROXY_NAME: &str = "meridian-proxy";

/// What every service's app name starts with; anything else on a server is
/// not a service's.
pub const APP_PREFIX: &str = "svc-";

/// The app name, and so the proxy service prefix, of service `id`.
pub fn app_name(id: i64) -> String {
    format!("{APP_PREFIX}{id}")
}

/// The service id an app name holds, when it is a service's.
pub fn service_of_app(app: &str) -> Option<i64> {
    app.strip_prefix(APP_PREFIX)?
        .parse()
        .ok()
        .filter(|id: &i64| *id > 0)
}

/// An app container's name, `<app>-<role>-<version>`. The agent reads the
/// version back from after the `<app>-<role>-` prefix.
pub fn container_name(app: &str, role: &str, version: &str) -> String {
    format!("{app}-{role}-{version}")
}
