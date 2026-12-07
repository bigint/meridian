//! Answers are cached a minute: every telemetry row names one, and they rarely change.

use std::collections::HashMap;
use std::hash::Hash;
use std::sync::{Mutex, PoisonError};
use std::time::{Duration, Instant};
use uuid::Uuid;

use crate::desired;
use crate::store::Store;

const TTL: Duration = Duration::from_mins(1);

#[derive(Clone, Copy, Debug)]
struct Entry<V> {
    value: V,
    until: Instant,
}

#[derive(Debug, Default)]
pub struct Resolver {
    services: Mutex<HashMap<Uuid, Entry<Uuid>>>,
    deployments: Mutex<HashMap<Uuid, Entry<(Uuid, Uuid)>>>,
    runs: Mutex<HashMap<(Uuid, Uuid), Entry<bool>>>,
}

impl Resolver {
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
    // Lapsed answers go as new ones come, so the map holds only live ones.
    cache.retain(|_, entry| now < entry.until);
    cache.insert(
        id,
        Entry {
            value,
            until: now + TTL,
        },
    );
}
