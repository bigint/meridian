//! Readers never lock: each change publishes a new snapshot, so no request sees half a change.

use std::collections::HashMap;
use std::pin::pin;
use std::sync::atomic::{AtomicU64, AtomicUsize, Ordering, fence};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant};

use arc_swap::ArcSwap;
use tokio::sync::Notify;

use crate::service::Service;

pub fn normalize_host(host: &str) -> String {
    host_only(host).to_ascii_lowercase()
}

pub fn host_only(host: &str) -> &str {
    let host = without_port(host);
    let host = host.strip_prefix('[').unwrap_or(host);
    host.strip_suffix(']').unwrap_or(host)
}

/// A bare IPv6 address has several colons and no port.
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

/// After a failed connect; meanwhile its requests try another node's copy first.
const UNREACHABLE_FOR: Duration = Duration::from_secs(10);

#[derive(Debug)]
pub struct Target {
    addr: String,
    in_flight: AtomicUsize,
    idle: Notify,
    made: Instant,
    /// Milliseconds after `made`; 0 while reachable.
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

    pub fn addr(&self) -> &str {
        &self.addr
    }

    pub fn is_unreachable(&self) -> bool {
        let until = self.down_until.load(Ordering::Relaxed);
        until != 0 && self.age_ms() < until
    }

    pub fn unreachable(&self) {
        let until = self
            .age_ms()
            .saturating_add(u64::try_from(UNREACHABLE_FOR.as_millis()).unwrap_or(u64::MAX));
        self.down_until.store(until, Ordering::Relaxed);
    }

    pub fn reached(&self) {
        // Read first: most requests find nothing to clear and leave the shared cache line alone.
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

    pub async fn drain(&self, timeout: Duration) -> Result<(), DrainTimeout> {
        let idle = async {
            loop {
                // Register before reading the count, so a lease dropped in between isn't missed.
                let mut notified = pin!(self.idle.notified());
                notified.as_mut().enable();
                // Pairs with the fence in `Table::acquire`: we see its lease, or it sees this target gone.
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

/// Stopping the old container is the caller's job either way.
#[derive(Debug, thiserror::Error)]
#[error("{in_flight} request(s) still in flight after {timeout:?}")]
pub struct DrainTimeout {
    pub in_flight: usize,
    pub timeout: Duration,
}

#[derive(Debug)]
pub struct Lease(Arc<Target>);

impl Lease {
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
    service: Arc<Service>,
    target: Arc<Target>,
}

#[derive(Debug, Clone, Default)]
struct Snapshot {
    hosts: HashMap<String, String>,
    services: HashMap<String, Entry>,
}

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

    /// A replaced target is never handed out: the table is reread after leasing and the lookup retried.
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

    /// Hosts that belonged to another service move to this one.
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
