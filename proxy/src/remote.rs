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

    pub fn set(&self, routes: Routes) {
        let routes: Routes = routes
            .into_iter()
            .filter(|(_, addrs)| !addrs.is_empty())
            .map(|(host, addrs)| (normalize_host(&host), addrs))
            .filter(|(host, _)| !host.is_empty())
            .collect();
        self.routes.store(Arc::new(routes));
    }

    pub fn routes(&self) -> Routes {
        Routes::clone(&self.routes.load())
    }

    /// Takes each address in turn, with the next one to fail over to.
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
