//! The routing table: which service serves a host, and where its requests go.
//!
//! Readers never lock. Every change builds a new immutable [`Snapshot`] and
//! publishes it at once, so a request sees either the table before a change
//! or after it, never half of one.

use std::collections::HashMap;
use std::pin::pin;
use std::sync::atomic::{AtomicU64, AtomicUsize, Ordering, fence};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant};

use arc_swap::ArcSwap;
use tokio::sync::Notify;

use crate::service::Service;

/// Lowercases `host` and strips a port and IPv6 brackets: `Example.com:443`
/// is `example.com`, `[::1]:80` is `::1`.
pub fn normalize_host(host: &str) -> String {
    host_only(host).to_ascii_lowercase()
}

/// `host` without a port or IPv6 brackets, its case kept: `Example.com:443`
/// is `Example.com`.
pub fn host_only(host: &str) -> &str {
    let host = without_port(host);
    let host = host.strip_prefix('[').unwrap_or(host);
    host.strip_suffix(']').unwrap_or(host)
}

/// `host` without its `:port`, when it has one. A bare IPv6 address has
/// several colons and no port.
fn without_port(host: &str) -> &str {
    if let Some(rest) = host.strip_prefix('[') {
        return match rest.find("]:") {
            Some(end) => &rest[..end],
            None => host,
        };
    }
    match host.split_once(':') {
        Some((name, port)) if !port.contains(':') => name,
        _ => host,
    }
}

/// Normalizes `hosts`, dropping empty and repeated ones and keeping order.
fn normalize_hosts(hosts: &[String]) -> Vec<String> {
    let mut out: Vec<String> = Vec::with_capacity(hosts.len());
    for host in hosts {
        let host = normalize_host(host);
        if !host.is_empty() && !out.contains(&host) {
            out.push(host);
        }
    }
    out
}

/// How long a target whose connect failed is taken as unreachable: requests
/// for its service go to a copy on another node first meanwhile.
const UNREACHABLE_FOR: Duration = Duration::from_secs(10);

/// One backend address. It counts the requests in flight to it, so a target
/// that a deploy or remove has replaced can be drained before its container
/// stops, and remembers a failed connect for a while.
#[derive(Debug)]
pub struct Target {
    addr: String,
    in_flight: AtomicUsize,
    idle: Notify,
    /// When the target was made: `down_until` counts from it.
    made: Instant,
    /// Until when, in milliseconds after `made`, the target is taken as
    /// unreachable; 0 while it isn't.
    down_until: AtomicU64,
}

impl Target {
    fn new(addr: String) -> Arc<Self> {
        Arc::new(Self {
            addr,
            in_flight: AtomicUsize::new(0),
            idle: Notify::new(),
            made: Instant::now(),
            down_until: AtomicU64::new(0),
        })
    }

    /// The backend's `host:port`.
    pub fn addr(&self) -> &str {
        &self.addr
    }

    /// Whether a connect to the backend failed within the last
    /// [`UNREACHABLE_FOR`], with none reaching it since.
    pub fn is_unreachable(&self) -> bool {
        let until = self.down_until.load(Ordering::Relaxed);
        until != 0 && self.age_ms() < until
    }

    /// Takes the backend as unreachable for [`UNREACHABLE_FOR`]: a connect
    /// to it just failed.
    pub fn unreachable(&self) {
        let until = self
            .age_ms()
            .saturating_add(u64::try_from(UNREACHABLE_FOR.as_millis()).unwrap_or(u64::MAX));
        self.down_until.store(until, Ordering::Relaxed);
    }

    /// Takes the backend as reachable again: a request reached it.
    pub fn reached(&self) {
        // Read first: most requests find nothing to clear, and leave the
        // shared count's cache line alone.
        if self.down_until.load(Ordering::Relaxed) != 0 {
            self.down_until.store(0, Ordering::Relaxed);
        }
    }

    fn age_ms(&self) -> u64 {
        u64::try_from(self.made.elapsed().as_millis()).unwrap_or(u64::MAX)
    }

    fn lease(self: &Arc<Self>) -> Lease {
        self.in_flight.fetch_add(1, Ordering::SeqCst);
        Lease(Arc::clone(self))
    }

    /// Waits until no request holds this target, for up to `timeout`.
    pub async fn drain(&self, timeout: Duration) -> Result<(), DrainTimeout> {
        let idle = async {
            loop {
                // Register for the wake-up before looking at the count, so a
                // lease dropped between the two can't be missed.
                let mut notified = pin!(self.idle.notified());
                notified.as_mut().enable();
                // Pairs with the fence in `Table::acquire`: either this load
                // sees that request's lease, or that request sees the table
                // without this target and lets the lease go.
                fence(Ordering::SeqCst);
                if self.in_flight.load(Ordering::SeqCst) == 0 {
                    return;
                }
                notified.await;
            }
        };
        tokio::time::timeout(timeout, idle)
            .await
            .map_err(|_| DrainTimeout {
                in_flight: self.in_flight.load(Ordering::SeqCst),
                timeout,
            })
    }
}

/// A drain that ran out of time with requests still in flight. Stopping the
/// old container is the caller's job either way.
#[derive(Debug, thiserror::Error)]
#[error("{in_flight} request(s) still in flight after {timeout:?}")]
pub struct DrainTimeout {
    pub in_flight: usize,
    pub timeout: Duration,
}

/// One request's hold on a target. Dropping it lets the target drain.
#[derive(Debug)]
pub struct Lease(Arc<Target>);

impl Lease {
    /// The target this lease holds.
    pub fn target(&self) -> &Arc<Target> {
        &self.0
    }
}

impl Drop for Lease {
    fn drop(&mut self) {
        if self.0.in_flight.fetch_sub(1, Ordering::SeqCst) == 1 {
            self.0.idle.notify_waiters();
        }
    }
}

#[derive(Debug, Clone)]
struct Entry {
    /// Shared with the requests routed to it, which only read it.
    service: Arc<Service>,
    target: Arc<Target>,
}

#[derive(Debug, Clone, Default)]
struct Snapshot {
    /// Normalized host to service name.
    hosts: HashMap<String, String>,
    services: HashMap<String, Entry>,
}

/// Maps hosts to services and each service to its current target.
#[derive(Debug, Default)]
pub struct Table {
    snapshot: ArcSwap<Snapshot>,
    /// Serializes writers; readers only load the snapshot.
    write: Mutex<()>,
}

impl Table {
    pub fn new() -> Self {
        Self::default()
    }

    /// The service for `host` and a lease on its current target. A target
    /// that a change has already replaced is never handed out: after taking
    /// the lease the table is read again, and a replaced target's lease is
    /// let go and the lookup retried.
    pub fn acquire(&self, host: &str) -> Option<(Arc<Service>, Lease)> {
        let host = normalize_host(host);
        loop {
            let snapshot = self.snapshot.load();
            let name = snapshot.hosts.get(&host)?;
            let entry = snapshot.services.get(name)?;
            let lease = entry.target.lease();
            // Pairs with the fence in `Target::drain`.
            fence(Ordering::SeqCst);
            let current = self.snapshot.load();
            if current
                .services
                .get(name)
                .is_some_and(|now| Arc::ptr_eq(&now.target, &entry.target))
            {
                return Some((Arc::clone(&entry.service), lease));
            }
            drop(lease);
        }
    }

    /// Installs `service` with a fresh target and returns the target it
    /// replaced, if the service existed. Hosts that belonged to another
    /// service move to this one.
    pub fn swap(&self, mut service: Service) -> Option<Arc<Target>> {
        let _write = self.write.lock().unwrap_or_else(PoisonError::into_inner);
        let mut next = Snapshot::clone(&self.snapshot.load());
        let Snapshot { hosts, services } = &mut next;

        service.hosts = normalize_hosts(&service.hosts);
        let old = services.get(&service.name).map(|previous| {
            for host in &previous.service.hosts {
                if hosts.get(host) == Some(&service.name) {
                    hosts.remove(host);
                }
            }
            Arc::clone(&previous.target)
        });
        for host in &service.hosts {
            if let Some(owner) = hosts.insert(host.clone(), service.name.clone())
                && owner != service.name
                && let Some(entry) = services.get_mut(&owner)
            {
                Arc::make_mut(&mut entry.service)
                    .hosts
                    .retain(|h| h != host);
            }
        }
        let target = Target::new(service.target.clone());
        let entry = Entry {
            service: Arc::new(service),
            target,
        };
        services.insert(entry.service.name.clone(), entry);

        self.snapshot.store(Arc::new(next));
        old
    }

    /// Deletes the service called `name` and returns its target, or `None`
    /// when there is no such service.
    pub fn remove(&self, name: &str) -> Option<Arc<Target>> {
        let _write = self.write.lock().unwrap_or_else(PoisonError::into_inner);
        let mut next = Snapshot::clone(&self.snapshot.load());
        let Snapshot { hosts, services } = &mut next;

        let entry = services.remove(name)?;
        for host in &entry.service.hosts {
            if hosts.get(host).is_some_and(|owner| owner == name) {
                hosts.remove(host);
            }
        }

        self.snapshot.store(Arc::new(next));
        Some(entry.target)
    }

    /// Every service, sorted by name.
    pub fn services(&self) -> Vec<Service> {
        let mut out: Vec<Service> = self
            .snapshot
            .load()
            .services
            .values()
            .map(|entry| Service::clone(&entry.service))
            .collect();
        out.sort_by(|a, b| a.name.cmp(&b.name));
        out
    }
}
