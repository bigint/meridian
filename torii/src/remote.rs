//! Remote routes: where the hosts served on other nodes go.
//!
//! Every node runs a connector of one shared Cloudflare Tunnel, so a request
//! can reach any node. One whose service runs elsewhere is sent on to that
//! node's Torii, at its mesh listener. The routes are replaced as a whole.

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};

use arc_swap::ArcSwap;

use crate::table::normalize_host;

/// Normalized host to the addresses of the other nodes' Torii that serve it.
pub type Routes = HashMap<String, Vec<String>>;

#[derive(Debug, Default)]
pub struct Remote {
    routes: ArcSwap<Routes>,
    next: AtomicU64,
}

impl Remote {
    pub fn new() -> Self {
        Self::default()
    }

    /// Replaces every route. Hosts are normalized; a host with no address is
    /// dropped.
    pub fn set(&self, routes: Routes) {
        let routes: Routes = routes
            .into_iter()
            .filter(|(_, addrs)| !addrs.is_empty())
            .map(|(host, addrs)| (normalize_host(&host), addrs))
            .filter(|(host, _)| !host.is_empty())
            .collect();
        self.routes.store(Arc::new(routes));
    }

    /// Every route.
    pub fn routes(&self) -> Routes {
        Routes::clone(&self.routes.load())
    }

    /// One address for `host`, taking each in turn.
    pub fn pick(&self, host: &str) -> Option<String> {
        let routes = self.routes.load();
        let addrs = routes.get(&normalize_host(host))?;
        let turn = self.next.fetch_add(1, Ordering::Relaxed);
        // The modulo keeps the index below `addrs.len()`, a usize.
        #[allow(clippy::cast_possible_truncation)]
        let index = (turn % addrs.len() as u64) as usize;
        addrs.get(index).cloned()
    }
}
