use std::collections::HashMap;
use std::time::Duration;

use tokio::time::Instant;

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

// Pinned by digest: it holds the tunnel's token.
const IMAGE: &str = "cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254";
// Only containers carrying this label are ours to remove.
const HASH_LABEL: &str = "meridian.tunnel.hash";
const TOKEN_LABEL: &str = "meridian.tunnel.token";
// HTTP/2: QUIC needs UDP 7844, often blocked, and cloudflared never falls back.
const COMMAND: [&str; 5] = ["tunnel", "--no-autoupdate", "--protocol", "http2", "run"];
const REGISTERED: &str = "Registered tunnel connection";
const CONNECTOR_ID: &str = "Generated Connector ID: ";
const LOG_TAIL: u32 = 1000;
const REGISTER_TIMEOUT: Duration = Duration::from_secs(20);
const REGISTER_INTERVAL: Duration = Duration::from_secs(1);
// Longer than cloudflared's own 30 s drain grace period.
const STOP_TIMEOUT: Duration = Duration::from_secs(35);
/// How long a connector being replaced or removed keeps serving once it needn't: time for Meridian
/// to see the change and point the domains elsewhere, so no request finds the tunnel empty.
const DRAIN: Duration = Duration::from_secs(60);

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

// Each container start, Docker's restarts included, makes a new connector id.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Running {
    pub container: String,
    pub started_at: String,
    pub connector: Connector,
}

// Make-before-break: a stopping cloudflared leaves the edge at once. `unwanted` is when the node
// was first told to run no connector, kept by the caller across passes.
pub async fn apply(
    engine: &Engine,
    tunnel: Option<&Tunnel>,
    unwanted: &mut Option<Instant>,
    shutdown: &CancellationToken,
) -> Result<(), TunnelError> {
    let ours = ours(engine).await?;
    let Some(tunnel) = tunnel else {
        if ours.is_empty() {
            *unwanted = None;
            return Ok(());
        }
        if !unwanted_long_enough(unwanted, Instant::now()) {
            return Ok(());
        }
        for container in &ours {
            drop_connector(engine, container).await?;
            tracing::info!("tunnel connector {} removed", container.name);
        }
        *unwanted = None;
        return Ok(());
    };
    *unwanted = None;
    // The name is the alias the proxy trusts.
    if let Some(named) = engine.inspect(NAME).await?
        && !made_by_meridian(&named.labels)
    {
        return Err(TunnelError::InTheWay);
    }

    let want = hash(IMAGE, &tunnel.token);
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
            (create(engine, tunnel, &want, shutdown).await?, since)
        }
    };
    if stale.is_empty() {
        return Ok(());
    }
    // Only one started this pass is waited for; a later pass looks once.
    let patience = if since == 0 {
        Duration::ZERO
    } else {
        REGISTER_TIMEOUT
    };
    if !registered(engine, &id, since, patience, shutdown).await? {
        return Err(TunnelError::NotRegistered);
    }
    // A later pass replaces the old ones, once the new one has served a while beside them.
    let started = engine.inspect(&id).await?.map(|details| details.started_at);
    if !started.is_none_or(|started| drained(&started, OffsetDateTime::now_utc())) {
        return Ok(());
    }
    for container in &stale {
        drop_connector(engine, container).await?;
        tracing::info!("tunnel connector {} replaced", container.name);
    }
    Ok(())
}

pub async fn ours(engine: &Engine) -> Result<Vec<Summary>, DockerError> {
    Ok(engine
        .list_labelled(HASH_LABEL)
        .await?
        .into_iter()
        .filter(|container| made_by_meridian(&container.labels))
        .collect())
}

fn made_by_meridian(labels: &HashMap<String, String>) -> bool {
    labels.get(HASH_LABEL).is_some_and(|hash| !hash.is_empty())
}

async fn create(
    engine: &Engine,
    tunnel: &Tunnel,
    want: &str,
    shutdown: &CancellationToken,
) -> Result<String, DockerError> {
    engine.pull(IMAGE, None, shutdown).await?;
    engine.ensure_network(NETWORK, None).await?;
    let name = format!("{NAME}-{}", want.get(..12).unwrap_or(want));
    let spec = Spec {
        image: ImageRef::parse(IMAGE).pinned(),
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
        healthcheck: true,
    };
    let id = engine.create(&name, spec).await?;
    engine.start(&id).await?;
    tracing::info!("tunnel connector {name} started ({IMAGE})");
    Ok(id)
}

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

// If one won't stop, the stopped ones start again so the node isn't half out of the tunnel.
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

/// Whether a connector that started at `started` has served long enough for the one it replaces to go.
fn drained(started: &str, now: OffsetDateTime) -> bool {
    OffsetDateTime::parse(started, &Rfc3339).map_or(true, |started| {
        now - started >= DRAIN || started.year() < 2000
    })
}

/// Notes when a connector first became unwanted; true once that was [`DRAIN`] ago.
fn unwanted_long_enough(since: &mut Option<Instant>, now: Instant) -> bool {
    now.duration_since(*since.get_or_insert(now)) >= DRAIN
}

// Hashed so the token never lands in a label.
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

#[cfg(test)]
mod tests {
    use super::*;

    fn at(rfc3339: &str) -> OffsetDateTime {
        OffsetDateTime::parse(rfc3339, &Rfc3339).unwrap()
    }

    #[test]
    fn a_new_connector_serves_beside_the_old_until_the_drain_is_over() {
        let started = "2026-12-09T10:00:00Z";
        assert!(!drained(started, at("2026-12-09T10:00:59Z")));
        assert!(drained(started, at("2026-12-09T10:01:00Z")));
    }

    #[test]
    fn a_start_time_that_cant_be_read_never_keeps_the_old_connector_forever() {
        assert!(drained("", at("2026-12-09T10:00:00Z")));
        assert!(drained("0001-01-01T00:00:00Z", at("2026-12-09T10:00:00Z")));
    }

    #[test]
    fn an_unwanted_connector_keeps_serving_for_the_drain_then_goes() {
        let start = Instant::now();
        let mut since = None;
        assert!(!unwanted_long_enough(&mut since, start));
        assert!(!unwanted_long_enough(
            &mut since,
            start + DRAIN - Duration::from_secs(1)
        ));
        assert!(unwanted_long_enough(&mut since, start + DRAIN));
    }
}
