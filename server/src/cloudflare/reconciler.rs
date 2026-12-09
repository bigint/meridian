//! A pass, a token being kept and a disconnect take turns, on every replica, so none sees the
//! tunnel half made. Only the leader runs passes; a kick reaches it as a signal.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::sync::Notify;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use super::pass::{Pass, Unreported};
use super::{Client, CloudflareError, EVERY, Status, rows, settings, token};
use crate::api::AppState;
use crate::live::Hub;
use crate::live::Topic;
use crate::store::{self, Held, Store};
use crate::tasks::Tasks;
use crate::vault::{Secret, Vault, secrets};
use crate::world::Worlds;

pub const MIN_GAP: Duration = Duration::from_secs(5);
/// "mericlfl"
const TURN: i64 = 0x6d65_7269_636c_666c;

#[derive(Clone, Debug)]
pub struct Reconciler {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    store: Store,
    vault: Vault,
    http: reqwest::Client,
    world: Worlds,
    kick: Arc<Notify>,
    /// Async: held across Cloudflare's answers. Holds when each unreported connector was first found.
    turn: tokio::sync::Mutex<Unreported>,
    last: Mutex<Status>,
}

#[derive(Debug)]
pub struct Passed {
    pub moved: bool,
    pub error: Option<CloudflareError>,
}

impl Reconciler {
    pub fn new(
        store: Store,
        vault: Vault,
        http: reqwest::Client,
        world: Worlds,
        kick: Arc<Notify>,
    ) -> Self {
        Self {
            inner: Arc::new(Inner {
                store,
                vault,
                http,
                world,
                kick,
                turn: tokio::sync::Mutex::new(Unreported::new()),
                last: Mutex::new(Status::default()),
            }),
        }
    }

    pub fn kick(&self) {
        self.inner.kick.notify_one();
    }

    /// The leader's last pass, as it saved it.
    pub async fn last(&self) -> Result<Status, sqlx::Error> {
        rows::status(self.inner.store.read()).await
    }

    /// Saved only when it differs from what is saved, which another leader may have written.
    async fn set_last(&self, status: Status) {
        let same = self.inner.last.lock().is_ok_and(|last| *last == status)
            && rows::status(self.inner.store.read())
                .await
                .is_ok_and(|saved| saved == status);
        if same {
            return;
        }
        let saved = async {
            let mut tx = self.inner.store.write().await?;
            rows::put_status(&mut *tx, &status, store::now()).await?;
            tx.commit().await
        };
        match saved.await {
            Ok(()) => {
                if let Ok(mut last) = self.inner.last.lock() {
                    *last = status;
                }
            }
            Err(err) => {
                tracing::warn!(error = report(&err), "cloudflare: couldn't save the status");
            }
        }
    }

    /// The turn of every replica, and this one's unreported connectors.
    async fn turn(&self) -> Result<(Held, tokio::sync::MutexGuard<'_, Unreported>), sqlx::Error> {
        let turn = self.inner.turn.lock().await;
        let held = self.inner.store.hold(TURN).await?;
        Ok((held, turn))
    }

    pub fn client(&self, token: &str) -> Client {
        Client::new(token.to_owned(), self.inner.http.clone())
    }

    pub async fn run(&self, live: Hub, cancel: CancellationToken) {
        let mut every = tokio::time::interval_at(Instant::now() + EVERY, EVERY);
        every.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            let passed = tokio::select! {
                () = cancel.cancelled() => return,
                passed = self.pass() => passed,
            };
            if passed.moved {
                live.publish([Topic::Settings]);
            }
            if let Some(err) = passed.error {
                tracing::warn!(error = %report(&err), "cloudflare");
            }
            tokio::select! {
                () = cancel.cancelled() => return,
                () = tokio::time::sleep(MIN_GAP) => {}
            }
            tokio::select! {
                () = cancel.cancelled() => return,
                _ = every.tick() => {}
                () = self.inner.kick.notified() => {}
            }
        }
    }

    pub async fn pass(&self) -> Passed {
        let (held, mut turn) = match self.turn().await {
            Ok(turn) => turn,
            Err(err) => {
                return Passed {
                    moved: false,
                    error: Some(err.into()),
                };
            }
        };
        let passed = self.pass_in(&mut turn).await;
        drop(turn);
        held.release().await;
        passed
    }

    async fn pass_in(&self, turn: &mut Unreported) -> Passed {
        let store = &self.inner.store;
        let vault = &self.inner.vault;
        let settings = match settings::load(store, vault).await {
            Ok(Some(settings)) => settings,
            Ok(None) => {
                self.set_last(Status::default()).await;
                return Passed {
                    moved: false,
                    error: None,
                };
            }
            Err(err) => {
                return Passed {
                    moved: false,
                    error: Some(err),
                };
            }
        };
        let client = self.client(&settings.token);
        let world = self.inner.world.now();
        let mut pass = Pass::new(store, vault, world, settings, client, turn);
        let error = pass.run().await.err();
        let moved = pass.moved;
        self.set_last(Status {
            problems: pass.problems,
            domains: pass.domains,
            targets: pass.targets,
            outside: pass.outside,
        })
        .await;
        Passed { moved, error }
    }

    pub async fn save_token(&self, token: &str) -> Result<String, CloudflareError> {
        let account = {
            let (held, _turn) = self.turn().await?;
            let client = self.client(token);
            let vault = &self.inner.vault;
            let kept =
                settings::check_and_keep(&self.inner.store, vault, &client, token, store::now())
                    .await;
            held.release().await;
            kept?
        };
        Ok(account)
    }

    /// Services keep their domains; returns what must be deleted by hand.
    pub async fn disconnect(&self) -> Result<Vec<String>, CloudflareError> {
        let (held, _turn) = self.turn().await?;
        let left = self.disconnect_in().await;
        held.release().await;
        left
    }

    async fn disconnect_in(&self) -> Result<Vec<String>, CloudflareError> {
        let store = &self.inner.store;
        let records = rows::dns_records(store.read()).await?;
        let tunnels: Vec<_> = rows::tunnels(store.read())
            .await?
            .into_iter()
            .filter_map(|t| t.tunnel_id.clone().map(|id| (t, id)))
            .collect();
        let mut left = Vec::new();
        match token(store, &self.inner.vault).await? {
            None => {
                left.extend(records.iter().map(|r| format!("DNS record {}", r.name)));
                left.extend(tunnels.iter().map(|(t, _)| format!("tunnel {}", t.name)));
            }
            Some(token) => {
                let client = self.client(&token);
                for r in &records {
                    if let Err(err) = client.delete_record(&r.zone_id, &r.record_id).await {
                        left.push(format!("DNS record {}: {}", r.name, report(&err)));
                    }
                }
                for (t, id) in &tunnels {
                    if let Err(err) = client.delete_tunnel(&t.account_id, id).await {
                        left.push(format!("tunnel {}: {}", t.name, report(&err)));
                    }
                }
            }
        }
        let mut tx = store.write().await?;
        rows::delete_dns_records(&mut *tx).await?;
        rows::delete_tunnels(&mut *tx).await?;
        rows::delete_account(&mut *tx).await?;
        secrets::delete(&mut *tx, Secret::CloudflareApiToken).await?;
        tx.commit().await?;
        self.set_last(Status::default()).await;
        Ok(left)
    }
}

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("cloudflare");
    let reconciler = state.cloudflare.clone();
    let live = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { reconciler.run(live, cancel).await });
}
