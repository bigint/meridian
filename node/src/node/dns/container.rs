use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::sha256_hex;
use tokio_util::sync::CancellationToken;

use super::{DIR, DnsError, INSTANCE_ENV, ready_path};
use crate::node::docker::{Engine, Limits, Restart, Spec, State};

pub const NAME: &str = "meridian-dns";
const NEXT_NAME: &str = "meridian-dns-next";
const OLD_NAME: &str = "meridian-dns-old";
const HASH_LABEL: &str = "meridian.dns.hash";
const STOP_TIMEOUT: Duration = Duration::from_secs(10);
pub(super) const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(250);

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

pub(super) async fn remove(engine: &Engine) -> Result<bool, DnsError> {
    recover(engine).await?;
    let Some(container) = engine.inspect(NAME).await? else {
        return Ok(false);
    };
    engine.stop(&container.id, STOP_TIMEOUT).await?;
    engine.remove(&container.id).await?;
    Ok(true)
}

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

fn made() -> String {
    let made = format!(
        "{:?}",
        (CMD, DIR, NETWORK, Restart::UnlessStopped, STOP_TIMEOUT)
    );
    let mut hash = sha256_hex(made.as_bytes());
    hash.truncate(32);
    hash
}
