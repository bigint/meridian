//! The connector of Meridian's shared Cloudflare Tunnel, which every node
//! that serves traffic runs beside the proxy. Cloudflare holds the tunnel's
//! configuration, which sends every request to the proxy's tunnel listener on
//! whichever node it reached.

use meridian_proto::container::CONNECTOR_NAME as NAME;
use meridian_proto::node::Tunnel;
use meridian_proto::runtime::report;
use meridian_proto::sha256_hex;
use tokio_util::sync::CancellationToken;

use super::docker::{Details, DockerError, Engine, ImageRef, Restart, Spec, State};
use super::proxy::{NETWORK, STOP_TIMEOUT};

/// The connector run without `MERIDIAN_CLOUDFLARED_IMAGE`, by digest: it
/// holds the tunnel's token.
pub const DEFAULT_IMAGE: &str = "cloudflare/cloudflared:2026.11.2@sha256:55c7e3e8d89d5e8d20b75a82f3602cbf98e06db406e73e282073cfdc5a9a3af6";
/// Holds a hash of what the connector was made with, so a new token or
/// image replaces it. Only a container carrying it is meridian-node's to remove.
const HASH_LABEL: &str = "meridian.tunnel.hash";
/// Over HTTP/2: QUIC needs UDP 7844 to Cloudflare's edge, which many
/// networks drop, and cloudflared keeps retrying QUIC rather than falling
/// back.
const COMMAND: [&str; 5] = ["tunnel", "--no-autoupdate", "--protocol", "http2", "run"];

#[derive(Debug, thiserror::Error)]
pub enum TunnelError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error("a container named {NAME} that meridian-node didn't make is in the way")]
    InTheWay,
}

/// Runs the connector `tunnel` asks for, from `image`, or removes meridian-node's
/// connector when there is no tunnel. The caller makes the proxy run first,
/// so the connector always has somewhere to send Cloudflare's requests.
pub async fn apply(
    engine: &Engine,
    image: &str,
    tunnel: Option<&Tunnel>,
    shutdown: &CancellationToken,
) -> Result<(), TunnelError> {
    let existing = engine.inspect(NAME).await?;
    let Some(tunnel) = tunnel else {
        if let Some(container) = existing.filter(made_by_meridian) {
            drop_connector(engine, &container).await?;
            tracing::info!("tunnel connector removed");
        }
        return Ok(());
    };

    let want = hash(image, &tunnel.token);
    if let Some(container) = &existing
        && container.labels.get(HASH_LABEL) == Some(&want)
    {
        if matches!(container.state, State::Created | State::Exited) {
            engine.start(&container.id).await?;
        }
        return Ok(());
    }
    engine.pull(image, shutdown).await?;
    if let Some(container) = &existing {
        if !made_by_meridian(container) {
            return Err(TunnelError::InTheWay);
        }
        drop_connector(engine, container).await?;
    }
    engine.ensure_network(NETWORK, None).await?;
    let spec = Spec {
        image: ImageRef::parse(image).pinned(),
        cmd: COMMAND.map(str::to_owned).to_vec(),
        env: vec![format!("TUNNEL_TOKEN={}", tunnel.token)],
        labels: [(HASH_LABEL.to_owned(), want)].into(),
        binds: Vec::new(),
        network: NETWORK.to_owned(),
        dns: Vec::new(),
        restart: Restart::Always,
        cap_drop: Vec::new(),
        stop_timeout: None,
    };
    let id = engine.create(NAME, spec).await?;
    engine.start(&id).await?;
    tracing::info!("tunnel connector started ({image})");
    // The replaced connector's image, unless the new one runs it too.
    if let Some(container) = &existing
        && let Err(err) = engine.remove_image(&container.image_id).await
    {
        tracing::warn!("{}", report(&err));
    }
    Ok(())
}

/// Takes this node out of the tunnel: stops meridian-node's running
/// connector, which ends its connections to Cloudflare and finishes the
/// requests in flight, so Cloudflare sends this node's share of requests
/// to the other nodes' connectors meanwhile. Returns the connector's id, to
/// start it again; none when none was running. One left stopped is started
/// again by the next [`apply`].
pub async fn pause(engine: &Engine) -> Result<Option<String>, DockerError> {
    let Some(container) = engine.inspect(NAME).await?.filter(made_by_meridian) else {
        return Ok(None);
    };
    if !matches!(container.state, State::Running | State::Restarting) {
        return Ok(None);
    }
    engine.stop(&container.id, STOP_TIMEOUT).await?;
    tracing::info!("tunnel connector stopped: this server takes no traffic until it is back");
    Ok(Some(container.id))
}

/// Whether meridian-node made `container`: only such a connector is its to
/// stop or remove.
fn made_by_meridian(container: &Details) -> bool {
    container
        .labels
        .get(HASH_LABEL)
        .is_some_and(|hash| !hash.is_empty())
}

async fn drop_connector(engine: &Engine, container: &Details) -> Result<(), DockerError> {
    if matches!(container.state, State::Running | State::Restarting) {
        engine.stop(&container.id, STOP_TIMEOUT).await?;
    }
    engine.remove(&container.id).await
}

/// The first 16 bytes, in hex, of the SHA-256 of the connector's image,
/// command and token: the token itself is never put in a label.
fn hash(image: &str, token: &str) -> String {
    let input = format!("{image}\0{}\0{token}", COMMAND.join(" "));
    let mut hash = sha256_hex(input.as_bytes());
    hash.truncate(32);
    hash
}
