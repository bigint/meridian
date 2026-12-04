//! Which project a service belongs to, and which service and project a
//! deployment does, from the store, each answer remembered for a minute:
//! every telemetry row and build log line names one, and they rarely
//! change.

use std::collections::HashMap;
use std::sync::{Mutex, PoisonError};
use std::time::{Duration, Instant};

use crate::store::Store;

/// How long an answer is remembered, and how many of each.
const TTL: Duration = Duration::from_mins(1);
const LIMIT: usize = 10_000;

/// A remembered answer: zeros for one that doesn't exist.
#[derive(Clone, Copy, Debug)]
struct Entry {
    project: i64,
    service: i64,
    until: Instant,
}

/// The resolver. Shared by the requests of the telemetry endpoint, so its
/// caches sit behind a lock held only to look up or remember.
#[derive(Debug, Default)]
pub struct Resolver {
    services: Mutex<HashMap<i64, Entry>>,
    deployments: Mutex<HashMap<i64, Entry>>,
}

impl Resolver {
    /// The project a service belongs to; 0 when there is no such service.
    pub async fn project(&self, store: &Store, service: i64) -> Result<i64, sqlx::Error> {
        if service <= 0 {
            return Ok(0);
        }
        if let Some(entry) = get(&self.services, service) {
            return Ok(entry.project);
        }
        let project = sqlx::query_scalar::<_, i64>("SELECT project_id FROM services WHERE id = $1")
            .bind(service)
            .fetch_optional(store.read())
            .await?
            .unwrap_or(0);
        put(&self.services, service, project, 0);
        Ok(project)
    }

    /// The project and service a deployment belongs to; zeros when there is
    /// no such deployment.
    pub async fn deployment(&self, store: &Store, id: i64) -> Result<(i64, i64), sqlx::Error> {
        if id <= 0 {
            return Ok((0, 0));
        }
        if let Some(entry) = get(&self.deployments, id) {
            return Ok((entry.project, entry.service));
        }
        let service =
            sqlx::query_scalar::<_, i64>("SELECT service_id FROM deployments WHERE id = $1")
                .bind(id)
                .fetch_optional(store.read())
                .await?;
        let (project, service) = match service {
            Some(service) => (self.project(store, service).await?, service),
            None => (0, 0),
        };
        put(&self.deployments, id, project, service);
        Ok((project, service))
    }
}

fn get(cache: &Mutex<HashMap<i64, Entry>>, id: i64) -> Option<Entry> {
    let cache = cache.lock().unwrap_or_else(PoisonError::into_inner);
    cache
        .get(&id)
        .copied()
        .filter(|entry| Instant::now() < entry.until)
}

fn put(cache: &Mutex<HashMap<i64, Entry>>, id: i64, project: i64, service: i64) {
    let mut cache = cache.lock().unwrap_or_else(PoisonError::into_inner);
    let now = Instant::now();
    if cache.len() >= LIMIT {
        cache.retain(|_, entry| now < entry.until);
        if cache.len() >= LIMIT {
            cache.clear();
        }
    }
    cache.insert(
        id,
        Entry {
            project,
            service,
            until: now + TTL,
        },
    );
}
