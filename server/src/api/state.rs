//! Every field is cheap to clone (an `Arc` inside), so the state is cloned per request.

use std::sync::Arc;
use std::time::Duration;
use tokio::sync::Notify;

use crate::auth::Auth;
use crate::clickhouse;
use crate::cloudflare::Reconciler;
use crate::config::Config;
use crate::desired;
use crate::githost::GitHub;
use crate::ingest;
use crate::live::{Hub, Replica, Topic};
use crate::store::Store;
use crate::vault::Vault;
use crate::web::Files;
use crate::world::Worlds;
use uuid::Uuid;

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
        // One kick for both: the hub's signal wakes the leader's Cloudflare pass.
        let kick = Arc::new(Notify::new());
        let live = Hub::new(
            store.clone(),
            auth.grants().clone(),
            Replica::new(&config),
            kick.clone(),
        );
        let cloudflare = Reconciler::new(
            store.clone(),
            vault.clone(),
            http.clone(),
            world.clone(),
            kick,
        );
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
            ingest: ingest::Queue::default(),
            cloudflare,
            clickhouse,
            git,
            web,
            started,
            world,
        })
    }

    /// Pages showing the topics refresh, and Cloudflare looks again.
    pub fn changed(&self, topics: impl IntoIterator<Item = Topic>) {
        self.live.publish(topics);
        self.live.kick_cloudflare();
    }

    pub fn service_topics(&self, id: Uuid) -> Vec<Topic> {
        Topic::service(&self.world.now(), id)
    }

    pub fn server_topics(&self, id: Uuid) -> Vec<Topic> {
        Topic::server(&self.world.now(), id)
    }

    pub fn deployment_topics(&self, id: Uuid, service: Uuid) -> Vec<Topic> {
        Topic::deployment(&self.world.now(), id, service)
    }
}
