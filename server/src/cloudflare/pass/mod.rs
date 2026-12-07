//! Records changed or deleted by hand at Cloudflare are put back; only Meridian's own record failing ends a pass early.

mod records;
mod retire;
mod tunnel;

use std::collections::{BTreeMap, BTreeSet, HashMap};

use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::rows;
use super::settings::Settings;
use super::{Client, CloudflareError, tunnel_target};
use crate::store::Store;
use crate::vault::Vault;

pub(super) type Unreported = HashMap<String, OffsetDateTime>;

pub(super) struct Pass<'a> {
    store: &'a Store,
    vault: &'a Vault,
    settings: Settings,
    client: Client,
    unreported: &'a mut Unreported,
    pub problems: Vec<String>,
    pub domains: BTreeMap<String, String>,
    pub outside: BTreeSet<String>,
    pub moved: bool,
}

impl<'a> Pass<'a> {
    pub fn new(
        store: &'a Store,
        vault: &'a Vault,
        settings: Settings,
        client: Client,
        unreported: &'a mut Unreported,
    ) -> Self {
        Self {
            store,
            vault,
            settings,
            client,
            unreported,
            problems: Vec::new(),
            domains: BTreeMap::new(),
            outside: BTreeSet::new(),
            moved: false,
        }
    }

    fn problem(&mut self, message: String) {
        self.problems.push(message);
    }

    fn domain_problem(&mut self, name: &str, message: String) {
        self.domains.insert(name.to_owned(), message.clone());
        self.problems.push(message);
    }

    pub async fn run(&mut self) -> Result<(), CloudflareError> {
        let zones = match self.client.list_zones().await {
            Ok(zones) => zones,
            Err(err) => {
                self.problem(format!(
                    "The zones the token can see couldn't be read: {}",
                    report(&err)
                ));
                return Ok(());
            }
        };
        let Some(target) = self.tunnel().await? else {
            return Ok(());
        };
        self.records(&zones, &target).await
    }

    async fn tunnel(&mut self) -> Result<Option<String>, CloudflareError> {
        let row = match rows::tunnel(self.store.read()).await? {
            None => self.new_row().await?,
            Some(old) if old.account_id != self.settings.account_id => {
                if let Err(err) = self.drop_tunnel(&old).await {
                    self.problem(format!(
                        "The tunnel {} in the old account wasn't deleted: {}; delete it in Cloudflare",
                        old.name,
                        report(&err)
                    ));
                    let mut tx = self.store.write().await?;
                    rows::delete_tunnel(&mut *tx).await?;
                    tx.commit().await?;
                }
                self.new_row().await?
            }
            Some(row) => row,
        };
        let (row, tunnel_id) = match row.tunnel_id.clone() {
            Some(id) => (row, id),
            None => match self.make(&row).await {
                Ok(id) => {
                    self.moved = true;
                    (row, id)
                }
                Err(err) => {
                    self.note(&row, &err).await;
                    self.problem(format!("No tunnel yet: {}", report(&err)));
                    return Ok(None);
                }
            },
        };
        let tunnel = match self.check(&row, &tunnel_id).await {
            Ok(None) => {
                self.problem(
                    "The tunnel was deleted at Cloudflare; Meridian makes it again".to_owned(),
                );
                return Ok(None);
            }
            Ok(Some(tunnel)) => Some(tunnel),
            Err(err) => {
                self.problem(format!(
                    "The tunnel's status couldn't be read: {}",
                    report(&err)
                ));
                None
            }
        };
        if rows::rotation_due(self.store.read()).await? {
            match self.rotate(&tunnel_id).await {
                Ok(()) => self.moved = true,
                Err(err) => self.problem(format!(
                    "The tunnel's token wasn't changed after a node lost its access: {}",
                    report(&err)
                )),
            }
        } else if let Some(tunnel) = tunnel
            && let Err(err) = self.retire(&row, &tunnel_id, &tunnel).await
        {
            self.problem(format!(
                "The connectors no live node runs with the tunnel's token weren't hung up: {}",
                report(&err)
            ));
        }
        Ok(Some(tunnel_target(&tunnel_id)))
    }
}
