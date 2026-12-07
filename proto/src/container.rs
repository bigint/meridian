use uuid::Uuid;

pub const APP_LABEL: &str = "service";
pub const PROJECT_ID_LABEL: &str = "meridian.project";
pub const SERVICE_ID_LABEL: &str = "meridian.service";
pub const DEPLOYMENT_ID_LABEL: &str = "meridian.deployment";
pub const VERSION_LABEL: &str = "meridian.version";

pub const PROXY_NAME: &str = "meridian-proxy";
/// The agent finds proxies by it, even one taking over under another name during an upgrade.
pub const PROXY_LABEL: &str = "meridian.proxy.hash";
/// The proxy trusts its tunnel listener only from the IPs Docker's DNS gives for this name.
pub const CONNECTOR_NAME: &str = "cloudflared";

pub const APP_PREFIX: &str = "svc-";

pub fn app_name(id: Uuid) -> String {
    format!("{APP_PREFIX}{id}")
}

pub fn service_of_app(app: &str) -> Option<Uuid> {
    app.strip_prefix(APP_PREFIX)?
        .parse()
        .ok()
        .filter(|id: &Uuid| !id.is_nil())
}

pub fn container_name(app: &str, version: &str) -> String {
    format!("{app}-{version}")
}
