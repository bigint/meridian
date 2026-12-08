//! Every field is cheap to clone (an `Arc` inside), so the state is cloned per request.

use std::sync::Arc;
use std::time::Duration;

use crate::auth::Auth;
use crate::clickhouse;
use crate::cloudflare::Reconciler;
use crate::config::Config;
use crate::desired;
use crate::githost::GitHub;
use crate::ingest;
use crate::live::Hub;
use crate::store::Store;
use crate::vault::Vault;
use crate::web::Files;
use crate::world::Worlds;

pub const HTTP_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum StateError {
    #[error("make the HTTP client")]
    Http(#[source] reqwest::Error),
}

#[derive(Clone)]
pub struct AppState {
    pub config: Arc<Config>,
    pub store: Store,
    pub vault: Vault,
    pub auth: Auth,
    pub http: reqwest::Client,
    pub live: Hub,
    pub ingest: ingest::Queue,
    pub cloudflare: Reconciler,
    pub clickhouse: clickhouse::Client,
    pub git: GitHub,
    pub web: Option<Files>,
    pub started: desired::Started,
    pub world: Worlds,
}

impl AppState {
    pub fn new(
        config: Config,
        store: Store,
        started: desired::Started,
        world: Worlds,
    ) -> Result<Self, StateError> {
        let vault = Vault::new(&config.secrets_key);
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
        let git = GitHub::new().map_err(StateError::Http)?;
        let web = config.web_dir.as_deref().map(Files::new);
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
            web,
            started,
            world,
        })
    }

    pub fn changed(&self) {
        self.live.changed();
        self.cloudflare.kick();
    }
}
