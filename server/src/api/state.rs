//! What every handler and background task shares: the configuration, the
//! store, the vault and sign-in, and a handle to each owner's service. Every
//! field is cheap to clone (an `Arc` inside), so the state is cloned per
//! request.

use std::sync::Arc;
use std::time::Duration;

use crate::auth::Auth;
use crate::clickhouse;
use crate::cloudflare::Reconciler;
use crate::config::Config;
use crate::desired;
use crate::githost::{GitHub, GitHubConfig};
use crate::ingest;
use crate::live::Hub;
use crate::store::Store;
use crate::telemetry::BuildLogs;
use crate::vault::Vault;
use crate::web::Web;

/// How long an outbound HTTP request (GitHub, Cloudflare) may take in all.
pub const HTTP_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum StateError {
    #[error("make the HTTP client")]
    Http(#[source] reqwest::Error),
}

/// The application state.
#[derive(Clone)]
pub struct AppState {
    pub config: Arc<Config>,
    pub store: Store,
    /// Seals and opens secrets; `None` without `MERIDIAN_SECRETS_KEY`, and
    /// then nothing secret can be kept.
    pub vault: Option<Vault>,
    pub auth: Auth,
    /// The outbound HTTP client (rustls with aws-lc-rs), with [`HTTP_TIMEOUT`].
    pub http: reqwest::Client,
    /// The live hub (server-live).
    pub live: Hub,
    /// The snapshot queue (server-live).
    pub ingest: ingest::Queue,
    /// The Cloudflare reconciler (server-cloudflare).
    pub cloudflare: Reconciler,
    /// ClickHouse, for history (server-obs).
    pub clickhouse: clickhouse::Client,
    /// The process's GitHub client (server-deploy).
    pub git: GitHub,
    /// Builds' log lines on their way to ClickHouse (server-obs).
    pub build_logs: BuildLogs,
    /// The Next.js server (server-core).
    pub web: Web,
    /// When this process started serving, its store migrated: no node
    /// could reach Meridian before, so a live node's silence, and a
    /// deployment's wait, count from no earlier than this (see `desired`).
    pub started: desired::Started,
}

impl AppState {
    /// The state for `config` over an open `store`.
    pub fn new(
        config: Config,
        store: Store,
        started: desired::Started,
    ) -> Result<Self, StateError> {
        let vault = config.secrets_key.as_ref().map(Vault::new);
        let auth = Auth::new(store.clone(), &config.secret_key, config.https);
        // GitHub refuses requests without a User-Agent.
        let http = reqwest::Client::builder()
            .user_agent(format!("meridian-server/{}", config.version))
            .timeout(HTTP_TIMEOUT)
            .build()
            .map_err(StateError::Http)?;
        let live = Hub::new(store.clone(), auth.grants().clone());
        let cloudflare = Reconciler::new(store.clone(), vault.clone(), http.clone());
        let clickhouse = clickhouse::Client::new(clickhouse::Conn::from(&config.clickhouse));
        let git = GitHub::new(GitHubConfig {
            token: config.github_token.clone(),
            api_url: config.github_api_url.clone(),
        });
        let build_logs = BuildLogs::new(clickhouse.clone());
        let web = Web::from_config(&config);
        Ok(Self {
            config: Arc::new(config),
            store,
            vault,
            auth,
            http,
            live,
            ingest: ingest::Queue::new(),
            cloudflare,
            clickhouse,
            git,
            build_logs,
            web,
            started,
        })
    }

    /// Tells open pages that something they show moved, and the Cloudflare
    /// reconciler that a service may have been placed, moved or removed.
    pub fn changed(&self) {
        self.live.changed();
        self.cloudflare.kick();
    }
}
