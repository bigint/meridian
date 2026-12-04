//! The names series groups and rows read with: services and servers as
//! they are called now, read once per request.

use std::collections::BTreeMap;

use super::OTHER;
use crate::store::Store;

/// Names for series groups, read from the store when first asked. Use one
/// per request.
#[derive(Debug)]
pub struct Labeler {
    store: Store,
    names: Option<Names>,
}

#[derive(Debug)]
struct Names {
    services: BTreeMap<i64, String>,
    servers: BTreeMap<i64, String>,
}

impl Labeler {
    pub fn new(store: Store) -> Self {
        Self { store, names: None }
    }

    async fn names(&mut self) -> Result<&Names, sqlx::Error> {
        if self.names.is_none() {
            let services = sqlx::query!("SELECT id, name FROM services")
                .fetch_all(self.store.read())
                .await?
                .into_iter()
                .map(|r| (r.id, r.name))
                .collect();
            // Deleted servers too: history outlives them.
            let servers = sqlx::query!("SELECT id, name FROM servers")
                .fetch_all(self.store.read())
                .await?
                .into_iter()
                .map(|r| (r.id, r.name))
                .collect();
            self.names = Some(Names { services, servers });
        }
        Ok(self.names.get_or_insert_with(|| Names {
            services: BTreeMap::new(),
            servers: BTreeMap::new(),
        }))
    }

    /// A service's name, or "deleted service <id>" when it is gone.
    pub async fn service(&mut self, id: i64) -> Result<String, sqlx::Error> {
        Ok(self
            .names()
            .await?
            .services
            .get(&id)
            .cloned()
            .unwrap_or_else(|| format!("deleted service {id}")))
    }

    /// A server's name, deleted ones included, or "server <id>".
    pub async fn server(&mut self, id: i64) -> Result<String, sqlx::Error> {
        Ok(self
            .names()
            .await?
            .servers
            .get(&id)
            .cloned()
            .unwrap_or_else(|| format!("server {id}")))
    }

    /// A container as "<server> · <first 12 characters of its id>".
    pub async fn replica(&mut self, server_id: i64, replica: &str) -> Result<String, sqlx::Error> {
        let short: String = replica.chars().take(12).collect();
        Ok(format!("{} · {short}", self.server(server_id).await?))
    }

    /// How a group of a series grouped `by` reads: a service's or server's
    /// name, a replica (`<server id>/<replica>`), "Other" past the top ten,
    /// an empty country as "Unknown", an empty path as "/", and anything else
    /// as it is.
    pub async fn label(&mut self, by: &str, group: &str) -> Result<String, sqlx::Error> {
        if group == OTHER {
            return Ok("Other".to_owned());
        }
        let id = |text: &str| text.parse::<i64>().unwrap_or(0);
        match by {
            "service" => self.service(id(group)).await,
            "server" => self.server(id(group)).await,
            "replica" => {
                let (server, replica) = group.split_once('/').unwrap_or((group, ""));
                self.replica(id(server), replica).await
            }
            "country" if group.is_empty() => Ok("Unknown".to_owned()),
            "path" if group.is_empty() => Ok("/".to_owned()),
            _ => Ok(group.to_owned()),
        }
    }
}
