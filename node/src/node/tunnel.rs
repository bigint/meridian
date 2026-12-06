//! The connector of Meridian's shared Cloudflare Tunnel, which every node
//! that serves traffic runs beside the proxy. Cloudflare holds the tunnel's
//! configuration, which sends every request to the proxy's tunnel listener on
//! whichever node it reached.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::container::CONNECTOR_NAME as NAME;
use meridian_proto::node::{Connector, Tunnel, token_hash};
use meridian_proto::runtime::report;
use meridian_proto::sha256_hex;
use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use tokio_util::sync::CancellationToken;

use super::docker::{DockerError, Engine, ImageRef, Limits, Restart, Spec, State, Summary};
use super::proxy::NETWORK;

/// The connector run without `MERIDIAN_CLOUDFLARED_IMAGE`, by digest: it
/// holds the tunnel's token.
pub const DEFAULT_IMAGE: &str = "cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254";
/// Holds a hash of what the connector was made with, so a new token or
/// image replaces it. Only a container carrying it is meridian-node's to remove.
const HASH_LABEL: &str = "meridian.tunnel.hash";
/// Holds [`token_hash`] of the token the connector runs, which this node
/// tells Meridian with the connector's id.
const TOKEN_LABEL: &str = "meridian.tunnel.token";
/// Over HTTP/2: QUIC needs UDP 7844 to Cloudflare's edge, which many
/// networks drop, and cloudflared keeps retrying QUIC rather than falling
/// back.
const COMMAND: [&str; 5] = ["tunnel", "--no-autoupdate", "--protocol", "http2", "run"];
/// What cloudflared logs each time Cloudflare's edge takes one of its
/// connections: from then on it serves.
const REGISTERED: &str = "Registered tunnel connection";
/// What cloudflared logs as it starts, before its connector id: the client
/// id Cloudflare lists its connections under.
const CONNECTOR_ID: &str = "Generated Connector ID: ";
/// How many of a connector's last log lines are searched for [`REGISTERED`].
const LOG_TAIL: u32 = 1000;
/// How long a pass waits for a new connector to connect before it leaves
/// the old one serving, for a later pass to replace.
const REGISTER_TIMEOUT: Duration = Duration::from_secs(20);
const REGISTER_INTERVAL: Duration = Duration::from_secs(1);
/// How long a connector has to stop before Docker kills it, whether
/// meridian-node stops it or Docker does (shutting down, or the host
/// rebooting): longer than cloudflared's own 30 s grace period for the
/// requests in flight, so it finishes draining them rather than being
/// killed as it does.
const STOP_TIMEOUT: Duration = Duration::from_secs(35);

#[derive(Debug, thiserror::Error)]
pub enum TunnelError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error("a container named {NAME} that meridian-node didn't make is in the way")]
    InTheWay,
    #[error("the new connector hasn't connected to Cloudflare yet, so the old one keeps serving")]
    NotRegistered,
    #[error("interrupted")]
    Cancelled,
}

/// A connector of meridian-node's that runs, as this node tells Meridian of
/// it, and which run of its container that is: each start, Docker's own
/// restarts included, is a new cloudflared run with a new connector id.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Running {
    /// Docker's id for its container.
    pub container: String,
    /// When its container last started, as Docker puts it.
    pub started_at: String,
    pub connector: Connector,
}

/// Runs the connector `tunnel` asks for, from `image`, or removes meridian-node's
/// connectors when there is no tunnel. The caller makes the proxy run first,
/// so the connector always has somewhere to send Cloudflare's requests.
///
/// A new token or image is make-before-break: the new connector starts
/// beside the old one, and the old one is stopped only once the new one has
/// connected to Cloudflare. Every node replaces its connector within a few
/// seconds of the others when the token changes, and a stopping cloudflared
/// leaves the edge at once, so stopping first would leave the tunnel with no
/// connector at all. Each connector's container is named for its hash and
/// carries the network alias [`NAME`], which the proxy trusts.
pub async fn apply(
    engine: &Engine,
    image: &str,
    tunnel: Option<&Tunnel>,
    shutdown: &CancellationToken,
) -> Result<(), TunnelError> {
    let ours = ours(engine).await?;
    let Some(tunnel) = tunnel else {
        for container in &ours {
            drop_connector(engine, container).await?;
            tracing::info!("tunnel connector {} removed", container.name);
        }
        return Ok(());
    };
    // Its name is the alias the proxy trusts.
    if let Some(named) = engine.inspect(NAME).await?
        && !made_by_meridian(&named.labels)
    {
        return Err(TunnelError::InTheWay);
    }

    let want = hash(image, &tunnel.token);
    let (current, stale): (Vec<Summary>, Vec<Summary>) = ours
        .into_iter()
        .partition(|container| container.labels.get(HASH_LABEL) == Some(&want));
    let now = || OffsetDateTime::now_utc().unix_timestamp();
    let (id, since) = match current.first() {
        Some(container) if matches!(container.state, State::Created | State::Exited) => {
            let since = now();
            engine.start(&container.id).await?;
            (container.id.clone(), since)
        }
        // Up since an earlier pass: whatever it logged counts.
        Some(container) => (container.id.clone(), 0),
        None => {
            let since = now();
            (create(engine, image, tunnel, &want, shutdown).await?, since)
        }
    };
    if stale.is_empty() {
        return Ok(());
    }
    // Only one this pass started is waited for; a later pass looks once.
    let patience = if since == 0 {
        Duration::ZERO
    } else {
        REGISTER_TIMEOUT
    };
    if !registered(engine, &id, since, patience, shutdown).await? {
        return Err(TunnelError::NotRegistered);
    }
    for container in &stale {
        drop_connector(engine, container).await?;
        tracing::info!("tunnel connector {} replaced", container.name);
    }
    Ok(())
}

/// meridian-node's connectors on this host, whatever their state.
pub async fn ours(engine: &Engine) -> Result<Vec<Summary>, DockerError> {
    Ok(engine
        .list_labelled(HASH_LABEL)
        .await?
        .into_iter()
        .filter(|container| made_by_meridian(&container.labels))
        .collect())
}

/// Whether a container's labels say meridian-node made it.
fn made_by_meridian(labels: &HashMap<String, String>) -> bool {
    labels.get(HASH_LABEL).is_some_and(|hash| !hash.is_empty())
}

/// Makes and starts the connector `tunnel` asks for, from `image`, whose
/// hash is `want`, and gives its id.
async fn create(
    engine: &Engine,
    image: &str,
    tunnel: &Tunnel,
    want: &str,
    shutdown: &CancellationToken,
) -> Result<String, DockerError> {
    engine.pull(image, None, shutdown).await?;
    engine.ensure_network(NETWORK, None).await?;
    let name = format!("{NAME}-{}", want.get(..12).unwrap_or(want));
    let spec = Spec {
        image: ImageRef::parse(image).pinned(),
        cmd: COMMAND.map(str::to_owned).to_vec(),
        env: vec![format!("TUNNEL_TOKEN={}", tunnel.token)],
        labels: [
            (HASH_LABEL.to_owned(), want.to_owned()),
            (TOKEN_LABEL.to_owned(), token_hash(&tunnel.token)),
        ]
        .into(),
        binds: Vec::new(),
        network: NETWORK.to_owned(),
        address: None,
        aliases: vec![NAME.to_owned()],
        dns: Vec::new(),
        restart: Restart::Always,
        cap_drop: Vec::new(),
        stop_timeout: Some(STOP_TIMEOUT),
        limits: Limits::default(),
    };
    let id = engine.create(&name, spec).await?;
    engine.start(&id).await?;
    tracing::info!("tunnel connector {name} started ({image})");
    Ok(id)
}

/// Whether connector `id` has connected to Cloudflare since second `since`,
/// asking again for up to `wait`.
async fn registered(
    engine: &Engine,
    id: &str,
    since: i64,
    wait: Duration,
    shutdown: &CancellationToken,
) -> Result<bool, TunnelError> {
    let deadline = tokio::time::Instant::now() + wait;
    loop {
        let logged = engine.last_logged(id, since, Some(LOG_TAIL), REGISTERED);
        if logged.await?.is_some() {
            return Ok(true);
        }
        if tokio::time::Instant::now() >= deadline {
            return Ok(false);
        }
        let pause = tokio::time::sleep(REGISTER_INTERVAL);
        if shutdown.run_until_cancelled(pause).await.is_none() {
            return Err(TunnelError::Cancelled);
        }
    }
}

/// meridian-node's connectors that run, each with the connector id its
/// cloudflared run made and the hash of its token, for Meridian to tell
/// this node's connectors apart from any other's. `known`, what the last
/// look found, spares reading the log of a connector that hasn't started
/// again since; else its log is read from when it started. One that hasn't
/// logged its id yet is left out, for a later look.
pub async fn running(engine: &Engine, known: &[Running]) -> Result<Vec<Running>, DockerError> {
    let mut running = Vec::new();
    for container in ours(engine).await? {
        let Some(token_hash) = container.labels.get(TOKEN_LABEL) else {
            continue;
        };
        if container.state != State::Running {
            continue;
        }
        let Some(details) = engine.inspect(&container.id).await? else {
            continue;
        };
        if let Some(same) = known
            .iter()
            .find(|r| r.container == container.id && r.started_at == details.started_at)
        {
            running.push(same.clone());
            continue;
        }
        let since = OffsetDateTime::parse(&details.started_at, &Rfc3339)
            .map_or(0, OffsetDateTime::unix_timestamp);
        let logged = engine
            .last_logged(&container.id, since, None, CONNECTOR_ID)
            .await?;
        let Some(id) = logged.as_deref().and_then(|l| l.split_whitespace().next()) else {
            continue;
        };
        running.push(Running {
            connector: Connector {
                id: id.to_owned(),
                token_hash: token_hash.clone(),
            },
            container: container.id,
            started_at: details.started_at,
        });
    }
    Ok(running)
}

/// Takes this node out of the tunnel: stops meridian-node's running
/// connectors, which ends their connections to Cloudflare and finishes the
/// requests in flight, so Cloudflare sends this node's share of requests
/// to the other nodes' connectors meanwhile. Returns the stopped
/// connectors' ids, for [`resume`]. When one won't stop, those it stopped
/// are started again, so the node isn't left half out of the tunnel.
pub async fn pause(engine: &Engine) -> Result<Vec<String>, DockerError> {
    let mut stopped = Vec::new();
    for container in ours(engine).await? {
        if !matches!(container.state, State::Running | State::Restarting) {
            continue;
        }
        if let Err(err) = engine.stop(&container.id, STOP_TIMEOUT).await {
            resume(engine, &stopped).await;
            return Err(err);
        }
        stopped.push(container.id);
    }
    if !stopped.is_empty() {
        tracing::info!("tunnel connector stopped: this server takes no traffic until it is back");
    }
    Ok(stopped)
}

/// Puts this node back in the tunnel: starts the connectors `ids`, such as
/// those [`pause`] stopped. One that won't start is only logged: the next
/// pass, or the next try while Meridian can't be reached, starts it.
pub async fn resume(engine: &Engine, ids: &[String]) {
    let mut started = false;
    for id in ids {
        match engine.start(id).await {
            Ok(()) => started = true,
            Err(err) => tracing::warn!("tunnel connector: {}", report(&err)),
        }
    }
    if started {
        tracing::info!("tunnel connector started again");
    }
}

/// Stops and removes a connector, then its image unless another container
/// still runs it.
async fn drop_connector(engine: &Engine, container: &Summary) -> Result<(), DockerError> {
    if matches!(container.state, State::Running | State::Restarting) {
        engine.stop(&container.id, STOP_TIMEOUT).await?;
    }
    engine.remove(&container.id).await?;
    if let Err(err) = engine.remove_image(&container.image_id).await {
        tracing::warn!("{}", report(&err));
    }
    Ok(())
}

/// The first 16 bytes, in hex, of the SHA-256 of the connector's image,
/// command, stop timeout and token: the token itself is never put in a
/// label.
fn hash(image: &str, token: &str) -> String {
    let input = format!(
        "{image}\0{}\0{}\0{token}",
        COMMAND.join(" "),
        STOP_TIMEOUT.as_secs()
    );
    let mut hash = sha256_hex(input.as_bytes());
    hash.truncate(32);
    hash
}
