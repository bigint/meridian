//! Taking an app off the host: the proxy stops routing each of its roles,
//! then its containers stop and go.

use std::collections::BTreeSet;

use meridian_proto::container::{APP_LABEL, ROLE_LABEL};

use super::DeployError;
use super::spec::service;
use crate::node::docker::Engine;
use crate::node::proxy::{Proxy, STOP_TIMEOUT};

/// Removes every container of `app` that has a role, after the proxy stops
/// routing to it. A container with the app's label but no role is not a
/// role's, and is left alone.
pub async fn remove(engine: &Engine, proxy: Proxy<'_>, app: &str) -> Result<(), DeployError> {
    let containers = engine.list(&[(APP_LABEL, app)]).await?;
    let roles: BTreeSet<&str> = containers
        .iter()
        .filter_map(|container| container.labels.get(ROLE_LABEL))
        .map(String::as_str)
        .filter(|role| !role.is_empty())
        .collect();
    for role in roles {
        proxy.remove(&service(app, role)).await?;
    }
    for container in &containers {
        if container
            .labels
            .get(ROLE_LABEL)
            .is_none_or(String::is_empty)
        {
            continue;
        }
        engine.stop(&container.id, STOP_TIMEOUT).await?;
        engine.remove(&container.id).await?;
    }
    Ok(())
}
