//! The Next.js server, which Meridian starts, supervises and reverse-proxies
//! every request to that isn't its own.
//!
//! The [`supervisor`] spawns Node from `MERIDIAN_WEB_DIR` (through `sudo` as
//! `MERIDIAN_WEB_USER` in the image), holds its stdin open, restarts it with
//! backoff when it exits, and probes `/healthz` at `MERIDIAN_WEB_ADDR` to say
//! whether it is ready. Without `MERIDIAN_WEB_DIR`, as in development,
//! something else runs Next.js and the supervisor only probes it. The
//! [`proxy`] answers 502 "starting" until then.
//!
//! Interface others use: [`Web::ready`] (the health check), and [`proxy`],
//! the router's fallback.

mod launch;
mod proxy;
mod supervisor;

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use axum::body::Body;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;

pub use self::proxy::{STARTING_BODY, proxy};
use self::supervisor::Supervisor;
use crate::api::AppState;
use crate::tasks::Tasks;

/// The Next.js server, as the rest of Meridian sees it. Cloning it is cheap:
/// clones share the ready flag and the proxy's connections.
#[derive(Clone, Debug)]
pub struct Web {
    ready: Arc<AtomicBool>,
    client: Client<HttpConnector, Body>,
}

impl Web {
    /// Not ready until the supervisor's probe says so.
    pub fn new() -> Self {
        Self {
            ready: Arc::new(AtomicBool::new(false)),
            client: proxy::client(),
        }
    }

    /// Whether Next.js answers its health probe.
    pub fn ready(&self) -> bool {
        self.ready.load(Ordering::Relaxed)
    }

    fn set_ready(&self, ready: bool) {
        self.ready.store(ready, Ordering::Relaxed);
    }
}

impl Default for Web {
    fn default() -> Self {
        Self::new()
    }
}

/// Starts the supervisor in the "web" group, the first made, so Next.js
/// stops last.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("web");
    let supervisor = Supervisor::new(&state.config, state.web.clone());
    let cancel = group.token();
    group.spawn(supervisor.run(cancel));
}
