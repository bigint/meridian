//! The resolver's container, [`NAME`]: `meridian-node dns` from
//! meridian-node's own image, on the host's network, with [`DIR`] mounted.
//! An upgrade starts the new one beside the old one, under [`NEXT_NAME`],
//! and once it listens, names it [`NAME`] and stops the old one.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::sha256_hex;
use tokio_util::sync::CancellationToken;

use super::{DIR, DnsError, INSTANCE_ENV, ready_path};
use crate::node::docker::{Engine, Limits, Restart, Spec, State};

/// The resolver's container.
pub const NAME: &str = "meridian-dns";
/// The name a new resolver starts under, beside the old one.
const NEXT_NAME: &str = "meridian-dns-next";
/// The name the old resolver stops under once the new one listens.
const OLD_NAME: &str = "meridian-dns-old";
/// Holds a hash of how meridian-node made the container, [`spec`], so an
/// upgrade replaces one made otherwise.
const HASH_LABEL: &str = "meridian.dns.hash";
/// How long a resolver has to stop: it answers in milliseconds.
const STOP_TIMEOUT: Duration = Duration::from_secs(10);
/// How long a new resolver has to listen.
pub(super) const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(250);

/// Makes the resolver run from `image`: what is left of an upgrade cut
/// short is cleared, a stopped one started, and one made when there is
/// none, which then has [`READY_TIMEOUT`] to listen.
pub(super) async fn keep(
    engine: &Engine,
    image: &str,
    shutdown: &CancellationToken,
) -> Result<(), DnsError> {
    recover(engine).await?;
    match engine.inspect(NAME).await? {
        Some(running) if running.state == State::Running => Ok(()),
        Some(stopped) => {
            engine.start(&stopped.id).await?;
            tracing::info!("started {NAME}");
            Ok(())
        }
        None => create(engine, NAME, image, shutdown).await,
    }
}

/// Replaces the resolver with one from `image` when it was made otherwise,
/// such as from another image: a running one goes on answering until the
/// new one listens beside it, and when the new one never does.
pub(super) async fn upgrade(
    engine: &Engine,
    image: &str,
    shutdown: &CancellationToken,
) -> Result<(), DnsError> {
    recover(engine).await?;
    let Some(old) = engine.inspect(NAME).await? else {
        return Ok(());
    };
    engine.pull(image, None, shutdown).await?;
    if old.image_id == engine.image_id(image).await?
        && old.labels.get(HASH_LABEL).map(String::as_str) == Some(made().as_str())
    {
        return Ok(());
    }
    tracing::info!("replacing {NAME} with {image}");
    if old.state != State::Running {
        engine.remove(&old.id).await?;
        return create(engine, NAME, image, shutdown).await;
    }
    if let Err(err) = create(engine, NEXT_NAME, image, shutdown).await {
        engine.remove(NEXT_NAME).await?;
        return Err(err);
    }
    engine.rename(&old.id, OLD_NAME).await?;
    engine.rename(NEXT_NAME, NAME).await?;
    engine.stop(&old.id, STOP_TIMEOUT).await?;
    engine.remove(&old.id).await?;
    tracing::info!("the new {NAME} took over");
    Ok(())
}

/// Removes the resolver; whether there was one.
pub(super) async fn remove(engine: &Engine) -> Result<bool, DnsError> {
    recover(engine).await?;
    let Some(container) = engine.inspect(NAME).await? else {
        return Ok(false);
    };
    engine.stop(&container.id, STOP_TIMEOUT).await?;
    engine.remove(&container.id).await?;
    Ok(true)
}

/// What is left of an upgrade cut short: a new resolver that never took
/// over is removed, or named the resolver when the old one is gone, and an
/// old one that was being stopped is removed.
async fn recover(engine: &Engine) -> Result<(), DnsError> {
    if let Some(next) = engine.inspect(NEXT_NAME).await? {
        if engine.inspect(NAME).await?.is_some() {
            engine.remove(&next.id).await?;
        } else {
            engine.rename(&next.id, NAME).await?;
        }
    }
    if let Some(old) = engine.inspect(OLD_NAME).await? {
        engine.remove(&old.id).await?;
    }
    Ok(())
}

/// Makes and starts resolver `name` from `image`, and waits until it
/// listens.
async fn create(
    engine: &Engine,
    name: &str,
    image: &str,
    shutdown: &CancellationToken,
) -> Result<(), DnsError> {
    engine.pull(image, None, shutdown).await?;
    let instance = format!("{:032x}", rand::random::<u128>());
    let id = engine.create(name, spec(image, &instance)).await?;
    engine.start(&id).await?;
    tracing::info!("started {name} ({image})");
    let ready = ready_path(&instance);
    let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
    loop {
        if tokio::fs::try_exists(&ready).await.unwrap_or(false) {
            // Best effort: it marks nothing else.
            let _ = tokio::fs::remove_file(&ready).await;
            return Ok(());
        }
        if tokio::time::Instant::now() >= deadline {
            return Err(DnsError::NotReady);
        }
        shutdown
            .run_until_cancelled(tokio::time::sleep(READY_INTERVAL))
            .await
            .ok_or(DnsError::Cancelled)?;
    }
}

/// How meridian-node makes a resolver from `image`: `meridian-node dns` on
/// the host's network, where the gateway is, with [`DIR`] at the same path,
/// `instance`, which it marks once it listens, and [`HASH_LABEL`].
fn spec(image: &str, instance: &str) -> Spec {
    Spec {
        image: image.to_owned(),
        cmd: CMD.map(str::to_owned).to_vec(),
        env: vec![format!("{INSTANCE_ENV}={instance}")],
        labels: HashMap::from([(HASH_LABEL.to_owned(), made())]),
        binds: vec![format!("{DIR}:{DIR}")],
        network: NETWORK.to_owned(),
        address: None,
        aliases: Vec::new(),
        dns: Vec::new(),
        restart: Restart::UnlessStopped,
        cap_drop: Vec::new(),
        stop_timeout: Some(STOP_TIMEOUT),
        limits: Limits::default(),
        healthcheck: true,
    }
}

const CMD: [&str; 1] = ["dns"];
const NETWORK: &str = "host";

/// A hash of [`spec`] but for the image, which is told by its id, and the
/// instance.
fn made() -> String {
    let made = format!(
        "{:?}",
        (CMD, DIR, NETWORK, Restart::UnlessStopped, STOP_TIMEOUT)
    );
    let mut hash = sha256_hex(made.as_bytes());
    hash.truncate(32);
    hash
}
