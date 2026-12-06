//! Which project a service belongs to, which service and project a
//! deployment does, and whether a service runs on a server, from the store,
//! each answer remembered for a minute: every telemetry row and build log
//! line names one, and they rarely change.

use std::collections::HashMap;
use std::hash::Hash;
use std::sync::{Mutex, PoisonError};
use std::time::{Duration, Instant};
use uuid::Uuid;

use crate::desired;
use crate::store::Store;

/// How long an answer is remembered, and how many of each.
const TTL: Duration = Duration::from_mins(1);
const LIMIT: usize = 10_000;

/// A remembered answer: nil ids for one that doesn't exist.
#[derive(Clone, Copy, Debug)]
struct Entry<V> {
    value: V,
    until: Instant,
}

/// The resolver. Shared by the requests of the telemetry endpoint, so its
/// caches sit behind a lock held only to look up or remember.
#[derive(Debug, Default)]
pub struct Resolver {
    /// Each service's project.
    services: Mutex<HashMap<Uuid, Entry<Uuid>>>,
    /// Each deployment's project and service.
    deployments: Mutex<HashMap<Uuid, Entry<(Uuid, Uuid)>>>,
    /// By server and service: whether it runs there.
    runs: Mutex<HashMap<(Uuid, Uuid), Entry<bool>>>,
}

impl Resolver {
    /// The project a service belongs to; nil when there is no such service.
    pub async fn project(&self, store: &Store, service: Uuid) -> Result<Uuid, sqlx::Error> {
        if service.is_nil() {
            return Ok(Uuid::nil());
        }
        if let Some(project) = get(&self.services, &service) {
            return Ok(project);
        }
        let project =
            sqlx::query_scalar::<_, Uuid>("SELECT project_id FROM services WHERE id = $1")
                .bind(service)
                .fetch_optional(store.read())
                .await?
                .unwrap_or_default();
        put(&self.services, service, project);
        Ok(project)
    }

    /// The project and service a deployment belongs to; nil ids when there
    /// is no such deployment.
    pub async fn deployment(&self, store: &Store, id: Uuid) -> Result<(Uuid, Uuid), sqlx::Error> {
        if id.is_nil() {
            return Ok((Uuid::nil(), Uuid::nil()));
        }
        if let Some(found) = get(&self.deployments, &id) {
            return Ok(found);
        }
        let service =
            sqlx::query_scalar::<_, Uuid>("SELECT service_id FROM deployments WHERE id = $1")
                .bind(id)
                .fetch_optional(store.read())
                .await?;
        let found = match service {
            Some(service) => (self.project(store, service).await?, service),
            None => (Uuid::nil(), Uuid::nil()),
        };
        put(&self.deployments, id, found);
        Ok(found)
    }

    /// Whether `service` runs, or ran, on `server`: see
    /// [`desired::ran_on`].
    pub async fn runs_on(
        &self,
        store: &Store,
        server: Uuid,
        service: Uuid,
    ) -> Result<bool, sqlx::Error> {
        if let Some(runs) = get(&self.runs, &(server, service)) {
            return Ok(runs);
        }
        let mut conn = store.read().acquire().await?;
        let runs = desired::ran_on(&mut conn, server, service).await?;
        put(&self.runs, (server, service), runs);
        Ok(runs)
    }
}

fn get<K: Hash + Eq, V: Copy>(cache: &Mutex<HashMap<K, Entry<V>>>, id: &K) -> Option<V> {
    let cache = cache.lock().unwrap_or_else(PoisonError::into_inner);
    cache
        .get(id)
        .filter(|entry| Instant::now() < entry.until)
        .map(|entry| entry.value)
}

fn put<K: Hash + Eq, V>(cache: &Mutex<HashMap<K, Entry<V>>>, id: K, value: V) {
    let mut cache = cache.lock().unwrap_or_else(PoisonError::into_inner);
    let now = Instant::now();
    if cache.len() >= LIMIT {
        cache.retain(|_, entry| now < entry.until);
        if cache.len() >= LIMIT {
            // Full of live answers: forget the oldest tenth, not everything,
            // so the next rows don't all ask the store at once.
            let mut untils: Vec<Instant> = cache.values().map(|entry| entry.until).collect();
            let (_, &mut cutoff, _) = untils.select_nth_unstable(LIMIT / 10);
            cache.retain(|_, entry| entry.until > cutoff);
        }
    }
    cache.insert(
        id,
        Entry {
            value,
            until: now + TTL,
        },
    );
}
