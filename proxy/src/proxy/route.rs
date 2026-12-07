use std::sync::Arc;

use super::{Proxy, REMOTE_SERVICE};
use crate::service::Service;
use crate::table::{Lease, Target};

impl Proxy {
    /// While the local copy is down the remote one goes first, so requests don't wait on a failing connect.
    pub(super) fn route(&self, host: &str) -> Option<Route> {
        if let Some((service, lease)) = self.table.acquire(host) {
            let local = Arc::clone(lease.target());
            let remote = self
                .remote
                .as_ref()
                .and_then(|remote| remote.pick(host))
                .map(|(target, _)| target);
            let (target, fallback, lease) = match remote {
                Some(remote) if local.is_unreachable() => {
                    (remote, Some(local.addr().to_owned()), None)
                }
                remote => (local.addr().to_owned(), remote, Some(lease)),
            };
            return Some(Route {
                target,
                fallback,
                service: Some(service),
                local: Some(local),
                lease,
            });
        }
        let (target, fallback) = self.remote.as_ref()?.pick(host)?;
        Some(Route {
            target,
            fallback,
            service: None,
            local: None,
            lease: None,
        })
    }
}

pub(super) struct Route {
    pub(super) target: String,
    pub(super) fallback: Option<String>,
    service: Option<Arc<Service>>,
    local: Option<Arc<Target>>,
    /// `None` for another node's copy: that node's proxy drains its own.
    pub(super) lease: Option<Lease>,
}

impl Route {
    pub(super) fn local_at(&self, addr: &str) -> Option<&Target> {
        self.local.as_deref().filter(|local| local.addr() == addr)
    }

    /// The other node's proxy logs it under the service's own name.
    pub(super) fn logged_service(&self) -> &str {
        if self.local_at(&self.target).is_some() {
            self.service_name()
        } else {
            REMOTE_SERVICE
        }
    }

    pub(super) fn service_name(&self) -> &str {
        self.service
            .as_ref()
            .map_or(REMOTE_SERVICE, |service| &service.name)
    }
}
