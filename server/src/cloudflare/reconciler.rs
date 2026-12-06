//! The reconciler: makes Cloudflare match Meridian's record every
//! [`EVERY`], and soon after a kick, but never two passes within
//! [`MIN_GAP`]. A pass, a token being kept and a disconnect take turns, so
//! none of them sees the tunnel half made by another.

use std::sync::{Arc, Mutex};
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::sync::Notify;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use url::Url;

use super::client::API;
use super::pass::{Pass, Unreported};
use super::{Client, CloudflareError, EVERY, Status, rows, settings, token};
use crate::api::AppState;
use crate::live::Hub;
use crate::store::{self, Store};
use crate::tasks::Tasks;
use crate::vault::{Secret, Vault, secrets};

/// The least time between two passes, however often kicked.
pub const MIN_GAP: Duration = Duration::from_secs(5);

/// The reconciler. Cloning it is cheap: clones share the kick, the turn and
/// the last status.
#[derive(Clone, Debug)]
pub struct Reconciler {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    store: Store,
    vault: Option<Vault>,
    http: reqwest::Client,
    api: Url,
    kick: Notify,
    /// Held through a pass, a token being kept, or a disconnect. Async, as
    /// each holds it across Cloudflare's answers. It holds what passes
    /// carry from one to the next: when each connector no node reports was
    /// first found so.
    turn: tokio::sync::Mutex<Unreported>,
    /// Only ever held to copy in or out.
    last: Mutex<Status>,
}

/// What a pass did.
#[derive(Debug)]
pub struct Passed {
    /// Whether anything a page shows changed.
    pub moved: bool,
    /// Set when Meridian's own record couldn't be read or written.
    pub error: Option<CloudflareError>,
}

impl Reconciler {
    /// The reconciler for Cloudflare's API.
    pub fn new(store: Store, vault: Option<Vault>, http: reqwest::Client) -> Self {
        // The constant is a valid URL.
        let api = Url::parse(API).unwrap_or_else(|_| unreachable!("API is a URL"));
        Self::with_api(store, vault, http, api)
    }

    /// The reconciler for a Cloudflare API served at `api`.
    pub fn with_api(store: Store, vault: Option<Vault>, http: reqwest::Client, api: Url) -> Self {
        Self {
            inner: Arc::new(Inner {
                store,
                vault,
                http,
                api,
                kick: Notify::new(),
                turn: tokio::sync::Mutex::new(Unreported::new()),
                last: Mutex::new(Status::default()),
            }),
        }
    }

    /// Asks for a pass soon: a service was placed, moved or removed, or a
    /// domain changed. Kicks while one is pending are one kick.
    pub fn kick(&self) {
        self.inner.kick.notify_one();
    }

    /// How the last pass went.
    pub fn last(&self) -> Status {
        self.inner
            .last
            .lock()
            .map_or_else(|_| Status::default(), |s| s.clone())
    }

    fn set_last(&self, status: Status) {
        if let Ok(mut last) = self.inner.last.lock() {
            *last = status;
        }
    }

    /// Cloudflare's API with `token`.
    pub fn client(&self, token: &str) -> Client {
        Client::new(
            token.to_owned(),
            self.inner.http.clone(),
            self.inner.api.clone(),
        )
    }

    /// Makes passes until `cancel`: one now, then every [`EVERY`] and when
    /// kicked, at least [`MIN_GAP`] apart. Tells `live` when one moved
    /// anything a page shows.
    pub async fn run(&self, live: Hub, cancel: CancellationToken) {
        let mut every = tokio::time::interval_at(Instant::now() + EVERY, EVERY);
        every.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            let passed = tokio::select! {
                () = cancel.cancelled() => return,
                passed = self.pass() => passed,
            };
            if passed.moved {
                live.changed();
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

    /// Brings Cloudflare in line once. With no token kept it does nothing
    /// and clears the last status.
    pub async fn pass(&self) -> Passed {
        let mut turn = self.inner.turn.lock().await;
        let store = &self.inner.store;
        let loaded = settings::load(store, self.inner.vault.as_ref()).await;
        let (settings, vault) = match (loaded, self.inner.vault.as_ref()) {
            (Ok(Some(settings)), Some(vault)) => (settings, vault),
            (Ok(_), _) => {
                self.set_last(Status::default());
                return Passed {
                    moved: false,
                    error: None,
                };
            }
            (Err(err), _) => {
                return Passed {
                    moved: false,
                    error: Some(err),
                };
            }
        };
        let client = self.client(&settings.token);
        let mut pass = Pass::new(store, vault, settings, client, &mut turn);
        let error = pass.run().await.err();
        self.set_last(Status {
            problems: pass.problems,
            domains: pass.domains,
            outside: pass.outside,
        });
        Passed {
            moved: pass.moved,
            error,
        }
    }

    /// Checks and keeps the API token, then asks for a pass. Gives the name
    /// of the account the tunnel is made in.
    pub async fn save_token(&self, token: &str) -> Result<String, CloudflareError> {
        let account = {
            let _turn = self.inner.turn.lock().await;
            let client = self.client(token);
            let vault = self.inner.vault.as_ref();
            settings::check_and_keep(&self.inner.store, vault, &client, token, store::now()).await?
        };
        self.kick();
        Ok(account)
    }

    /// Deletes every record Meridian made and the tunnel at Cloudflare,
    /// then forgets the token; services keep their domains. Gives what
    /// Cloudflare refused to delete, or what couldn't be deleted without the
    /// token, to be deleted by hand.
    pub async fn disconnect(&self) -> Result<Vec<String>, CloudflareError> {
        let _turn = self.inner.turn.lock().await;
        let store = &self.inner.store;
        let records = rows::dns_records(store.read()).await?;
        let tunnel = rows::tunnel(store.read())
            .await?
            .and_then(|t| t.tunnel_id.clone().map(|id| (t, id)));
        let mut left = Vec::new();
        match token(store, self.inner.vault.as_ref()).await? {
            None => {
                left.extend(records.iter().map(|r| format!("DNS record {}", r.name)));
                if let Some((t, _)) = &tunnel {
                    left.push(format!("tunnel {}", t.name));
                }
            }
            Some(token) => {
                let client = self.client(&token);
                for r in &records {
                    if let Err(err) = client.delete_record(&r.zone_id, &r.record_id).await {
                        left.push(format!("DNS record {}: {}", r.name, report(&err)));
                    }
                }
                if let Some((t, id)) = &tunnel
                    && let Err(err) = client.delete_tunnel(&t.account_id, id).await
                {
                    left.push(format!("tunnel {}: {}", t.name, report(&err)));
                }
            }
        }
        let mut tx = store.write().await?;
        rows::delete_dns_records(&mut *tx).await?;
        rows::delete_tunnel(&mut *tx).await?;
        rows::delete_account(&mut *tx).await?;
        secrets::delete(&mut *tx, Secret::CloudflareApiToken).await?;
        tx.commit().await?;
        self.set_last(Status::default());
        Ok(left)
    }
}

/// Runs the reconciler in the "cloudflare" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("cloudflare");
    let reconciler = state.cloudflare.clone();
    let live = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { reconciler.run(live, cancel).await });
}
