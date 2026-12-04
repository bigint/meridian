//! Remote routes: where the hosts served on other nodes go.
//!
//! Every node runs a connector of one shared Cloudflare Tunnel, so a request
//! can reach any node. One whose service runs elsewhere is sent on to that
//! node's proxy, at its mesh listener. The routes are replaced as a whole.

use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};

use arc_swap::ArcSwap;

use crate::table::normalize_host;

pub use meridian_proto::proxy::Routes;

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

    /// The address for `host`, taking each in turn, and the one after it to
    /// fail over to when there is another.
    pub fn pick(&self, host: &str) -> Option<(String, Option<String>)> {
        let routes = self.routes.load();
        let addrs = routes.get(&normalize_host(host))?;
        let turn = self.next.fetch_add(1, Ordering::Relaxed);
        // The modulo keeps the index below `addrs.len()`, a usize.
        #[allow(clippy::cast_possible_truncation)]
        let index = (turn % addrs.len() as u64) as usize;
        let next = (addrs.len() > 1).then(|| addrs[(index + 1) % addrs.len()].clone());
        Some((addrs.get(index)?.clone(), next))
    }
}
