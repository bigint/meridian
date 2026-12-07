// The service's volume stays until Meridian lists the service as deleted.

use meridian_proto::container::APP_LABEL;

use super::{DeployError, remove_images};
use crate::node::docker::Engine;
use crate::node::proxy::{Proxy, STOP_TIMEOUT};

// An app with no containers asks nothing of the proxy, which a server that never ran a unit doesn't have.
pub async fn remove(engine: &Engine, proxy: Proxy<'_>, app: &str) -> Result<(), DeployError> {
    let removed = engine.list(&[(APP_LABEL, app)]).await?;
    if removed.is_empty() {
        return Ok(());
    }
    proxy.remove(app).await?;
    let ids: Vec<&str> = removed.iter().map(|c| c.id.as_str()).collect();
    proxy.unroute(&ids).await?;
    for container in &removed {
        engine.stop(&container.id, STOP_TIMEOUT).await?;
        engine.remove(&container.id).await?;
    }
    remove_images(engine, &removed, "").await;
    Ok(())
}
