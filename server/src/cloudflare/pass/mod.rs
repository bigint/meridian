//! Records changed or deleted by hand at Cloudflare are put back; only Meridian's own record failing ends a pass early.

mod records;
mod retire;
mod tunnel;

use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::sync::Arc;

use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::rows::{self, TunnelRow};
use super::settings::Settings;
use super::{Client, CloudflareError, tunnel_target};
use crate::store::Store;
use crate::vault::Vault;
use crate::world::World;

/// How long no record may have moved before a tunnel nothing points at is deleted.
const RECORDS_SETTLE: time::Duration = time::Duration::minutes(5);

/// By tunnel key, when each connector no node reports was first found.
pub(super) type Unreported = HashMap<String, HashMap<String, OffsetDateTime>>;

pub(super) struct Pass<'a> {
    store: &'a Store,
    vault: &'a Vault,
    world: Arc<World>,
    settings: Settings,
    client: Client,
    unreported: &'a mut Unreported,
    pub problems: Vec<String>,
    pub domains: BTreeMap<String, String>,
    pub targets: BTreeMap<String, String>,
    pub outside: BTreeSet<String>,
    pub moved: bool,
}

impl<'a> Pass<'a> {
    pub fn new(
        store: &'a Store,
        vault: &'a Vault,
        world: Arc<World>,
        settings: Settings,
        client: Client,
        unreported: &'a mut Unreported,
    ) -> Self {
        Self {
            store,
            vault,
            world,
            settings,
            client,
            unreported,
            problems: Vec::new(),
            domains: BTreeMap::new(),
            targets: BTreeMap::new(),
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
        let regions = self.regions();
        let mut kept: BTreeMap<String, TunnelRow> = rows::tunnels(self.store.read())
            .await?
            .into_iter()
            .map(|row| (row.region.clone(), row))
            .collect();
        let mut targets = BTreeMap::new();
        let mut serving = BTreeMap::new();
        for region in &regions {
            if let Some((target, connected)) = self.tunnel(region, kept.remove(region)).await? {
                if connected {
                    serving.insert(region.clone(), target.clone());
                }
                targets.insert(region.clone(), target);
            }
        }
        if !targets.is_empty() {
            self.records(&zones, &targets, &serving).await?;
        }
        if serving.is_empty() && !self.targets.is_empty() {
            self.problem(
                "No edge server is connected to Cloudflare, so the public domains don't answer: \
                 check that an edge server is online, or turn edge on for one that is"
                    .to_owned(),
            );
        }
        // Left: the per-region tunnels of before the world tunnel, and any tunnel with no edges. Each goes once no record points at it and none has moved for a while.
        self.drop_unused(kept.into_values()).await
    }

    /// The world tunnel, when any edge exists; warns of the edges past the connector limit.
    fn regions(&mut self) -> BTreeSet<String> {
        let edges = self
            .world
            .targets
            .fleet
            .nodes
            .iter()
            .filter(|n| n.is_edge())
            .count();
        if edges > super::MAX_CONNECTORS {
            self.problem(format!(
                "{edges} edges; {} run the tunnel's connector",
                super::MAX_CONNECTORS
            ));
        }
        if edges == 0 {
            BTreeSet::new()
        } else {
            BTreeSet::from([super::WORLD_TUNNEL.to_owned()])
        }
    }

    /// The tunnel under `region`'s key, and whether a connector is connected to it.
    async fn tunnel(
        &mut self,
        region: &str,
        kept: Option<TunnelRow>,
    ) -> Result<Option<(String, bool)>, CloudflareError> {
        let row = match kept {
            None => self.new_row(region).await?,
            Some(old) if old.account_id != self.settings.account_id => {
                if let Err(err) = self.drop_tunnel(&old).await {
                    self.problem(format!(
                        "The tunnel {} in the old account wasn't deleted: {}; delete it in Cloudflare",
                        old.name,
                        report(&err)
                    ));
                    let mut tx = self.store.write().await?;
                    rows::delete_tunnel(&mut *tx, &old.region).await?;
                    tx.commit().await?;
                }
                self.new_row(region).await?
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
                    self.problem(format!("No tunnel for {region} yet: {}", report(&err)));
                    return Ok(None);
                }
            },
        };
        // Unread, it is taken as connected as it last was.
        let mut connected = row.connections > 0;
        let tunnel = match self.check(&row, &tunnel_id).await {
            Ok(None) => {
                self.problem(format!(
                    "The tunnel for {region} was deleted at Cloudflare; Meridian makes it again"
                ));
                return Ok(None);
            }
            Ok(Some(tunnel)) => {
                connected = tunnel.connections() > 0;
                Some(tunnel)
            }
            Err(err) => {
                self.problem(format!(
                    "The status of the tunnel for {region} couldn't be read: {}",
                    report(&err)
                ));
                None
            }
        };
        if rows::rotation_due(self.store.read(), region).await? {
            match self.rotate(region, &tunnel_id).await {
                Ok(()) => self.moved = true,
                Err(err) => self.problem(format!(
                    "The token of the tunnel for {region} wasn't changed after a node lost its access: {}",
                    report(&err)
                )),
            }
        } else if let Some(tunnel) = tunnel
            && let Err(err) = self.retire(&row, &tunnel_id, &tunnel).await
        {
            self.problem(format!(
                "The connectors of the tunnel for {region} that no live node runs with its token weren't hung up: {}",
                report(&err)
            ));
        }
        Ok(Some((tunnel_target(&tunnel_id), connected)))
    }

    /// A tunnel some record still points at is kept, so no domain goes dark.
    async fn drop_unused(
        &mut self,
        unused: impl Iterator<Item = TunnelRow>,
    ) -> Result<(), CloudflareError> {
        let pointed: BTreeSet<String> = rows::dns_records(self.store.read())
            .await?
            .into_iter()
            .map(|r| r.content)
            .collect();
        // Cloudflare's edges take a while to follow a record that moved; until then some still send
        // its visitors to the tunnel it left.
        let settled = rows::last_record_change(self.store.read())
            .await?
            .is_none_or(|at| crate::store::now() - at >= RECORDS_SETTLE);
        for row in unused {
            if let Some(id) = row
                .tunnel_id
                .as_deref()
                .filter(|id| pointed.contains(&tunnel_target(id)))
            {
                // Kept while a domain points at it: a node deleted since must not keep its token.
                if rows::rotation_due(self.store.read(), &row.region).await? {
                    match self.rotate(&row.region, id).await {
                        Ok(()) => self.moved = true,
                        Err(err) => self.problem(format!(
                            "The token of the tunnel for {}, which has no edges left, wasn't changed after a node lost its access: {}",
                            row.region,
                            report(&err)
                        )),
                    }
                }
                continue;
            }
            if !settled {
                continue;
            }
            if let Err(err) = self.drop_tunnel(&row).await {
                self.problem(format!(
                    "The tunnel for {}, which has no edges left, wasn't deleted: {}",
                    row.region,
                    report(&err)
                ));
            }
        }
        Ok(())
    }
}
