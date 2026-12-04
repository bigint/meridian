//! One pass of the reconciler: make or adopt the tunnel and read its status,
//! then make, point and delete DNS records so that each of every service's
//! domains is a CNAME to it. A record that fails is a problem of the pass,
//! and the rest go on; only the record Meridian keeps failing to be read or
//! written ends the pass early.

use std::collections::{BTreeMap, HashMap};

use super::client::RECORD_COMMENT;
use super::rows::{self, NewRecord, TunnelRow};
use super::settings::Settings;
use super::{Client, CloudflareError, ORIGIN, Zone, tunnel_target, zone_for};
use crate::report::report;
use crate::store::{self, Store};
use crate::vault::{Binding, Vault};

/// A pass in progress.
pub(super) struct Pass<'a> {
    store: &'a Store,
    vault: &'a Vault,
    settings: Settings,
    client: Client,
    pub problems: Vec<String>,
    /// The problems that name one domain, by name.
    pub domains: BTreeMap<String, String>,
    /// Whether anything a page shows changed.
    pub moved: bool,
}

/// A domain's record as the pass wants it.
struct Want {
    zone: String,
    service: i64,
}

impl<'a> Pass<'a> {
    pub fn new(store: &'a Store, vault: &'a Vault, settings: Settings, client: Client) -> Self {
        Self {
            store,
            vault,
            settings,
            client,
            problems: Vec::new(),
            domains: BTreeMap::new(),
            moved: false,
        }
    }

    fn problem(&mut self, message: String) {
        self.problems.push(message);
    }

    /// A problem with the record of the domain `name`.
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

    /// Makes the tunnel when there is none, or none in the account in use,
    /// and reads its status. Gives the tunnel's CNAME target, `None` while
    /// it has none.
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
        match self.check(&row, &tunnel_id).await {
            Ok(true) => {
                self.problem(
                    "The tunnel was deleted at Cloudflare; Meridian makes it again".to_owned(),
                );
                return Ok(None);
            }
            Ok(false) => {}
            Err(err) => self.problem(format!(
                "The tunnel's status couldn't be read: {}",
                report(&err)
            )),
        }
        Ok(Some(tunnel_target(&tunnel_id)))
    }

    /// Names the tunnel before Cloudflare makes it, so a pass that crashes
    /// after Cloudflare made it finds it again by name.
    async fn new_row(&self) -> Result<TunnelRow, CloudflareError> {
        let mut suffix = [0u8; 3];
        rand::fill(&mut suffix);
        let name = format!("meridian-{}", hex::encode(suffix));
        let mut tx = self.store.write().await?;
        let row =
            rows::create_tunnel(&mut *tx, &self.settings.account_id, &name, store::now()).await?;
        tx.commit().await?;
        Ok(row)
    }

    /// Has Cloudflare make the row's tunnel, or finds the one a crashed pass
    /// made, points it at [`ORIGIN`] and keeps its token. Gives its id.
    async fn make(&self, row: &TunnelRow) -> Result<String, CloudflareError> {
        let account = &self.settings.account_id;
        let tunnel = match self.client.find_tunnel(account, &row.name).await? {
            Some(tunnel) => tunnel,
            None => self.client.create_tunnel(account, &row.name).await?,
        };
        self.client
            .configure_tunnel(account, &tunnel.id, ORIGIN)
            .await?;
        let token = self.client.tunnel_token(account, &tunnel.id).await?;
        let sealed = self.vault.seal_str(Binding::TunnelToken, &token)?;
        let mut tx = self.store.write().await?;
        rows::set_tunnel_made(&mut *tx, Some(&tunnel.id), Some(&sealed), store::now()).await?;
        tx.commit().await?;
        Ok(tunnel.id)
    }

    /// Reads the tunnel's status. A tunnel deleted at Cloudflare is
    /// forgotten, so the next pass makes it again: `true` says so.
    async fn check(&mut self, row: &TunnelRow, tunnel_id: &str) -> Result<bool, CloudflareError> {
        let found = self
            .client
            .get_tunnel(&self.settings.account_id, tunnel_id)
            .await;
        let gone = match &found {
            Ok(tunnel) => tunnel.deleted(),
            Err(err) => err.is_not_found(),
        };
        if gone {
            self.moved = true;
            let mut tx = self.store.write().await?;
            rows::set_tunnel_made(&mut *tx, None, None, store::now()).await?;
            tx.commit().await?;
            return Ok(true);
        }
        let tunnel = match found {
            Ok(tunnel) => tunnel,
            Err(err) => {
                self.note(row, &err).await;
                return Err(err);
            }
        };
        let status = Some(tunnel.status.as_str()).filter(|s| !s.is_empty());
        let connections = i64::try_from(tunnel.connections()).unwrap_or(i64::MAX);
        if status != row.status.as_deref() || connections != row.connections {
            self.moved = true;
        }
        let mut tx = self.store.write().await?;
        rows::set_tunnel_status(&mut *tx, status, connections, None, store::now()).await?;
        tx.commit().await?;
        Ok(false)
    }

    /// Keeps `err` as the tunnel's error.
    async fn note(&self, row: &TunnelRow, err: &CloudflareError) {
        let message = report(err);
        let noted = async {
            let mut tx = self.store.write().await?;
            rows::set_tunnel_status(
                &mut *tx,
                row.status.as_deref(),
                row.connections,
                Some(&message),
                store::now(),
            )
            .await?;
            tx.commit().await
        };
        if let Err(err) = noted.await {
            tracing::warn!(error = %report(&err), "cloudflare: note the tunnel's error");
        }
    }

    /// Deletes the tunnel at Cloudflare, then forgets it.
    async fn drop_tunnel(&mut self, row: &TunnelRow) -> Result<(), CloudflareError> {
        if let Some(id) = &row.tunnel_id {
            self.client.delete_tunnel(&row.account_id, id).await?;
        }
        self.moved = true;
        let mut tx = self.store.write().await?;
        rows::delete_tunnel(&mut *tx).await?;
        tx.commit().await?;
        Ok(())
    }

    /// Makes, points and deletes records so that each of every service's
    /// domains is a CNAME to `target`, in whichever zone the token sees it
    /// in.
    async fn records(&mut self, zones: &[Zone], target: &str) -> Result<(), CloudflareError> {
        let mut wanted = BTreeMap::new();
        for domain in rows::domains(self.store.read()).await? {
            let name = domain.name;
            match zone_for(zones, &name) {
                None => self.domain_problem(
                    &name,
                    format!(
                        "{name} isn't in a zone the token can see: add its domain to the Cloudflare account"
                    ),
                ),
                Some(zone) if zone.account.id != self.settings.account_id => self.domain_problem(
                    &name,
                    format!(
                        "{name} is in another Cloudflare account than the tunnel; save CLOUDFLARE_API_TOKEN again"
                    ),
                ),
                Some(zone) => {
                    let want = Want {
                        zone: zone.id.clone(),
                        service: domain.service_id,
                    };
                    wanted.insert(name, want);
                }
            }
        }

        let mut have = HashMap::new();
        for row in rows::dns_records(self.store.read()).await? {
            if wanted.get(&row.name).is_some_and(|w| w.zone == row.zone_id) {
                have.insert(row.name.clone(), row);
                continue;
            }
            if let Err(err) = self
                .client
                .delete_record(&row.zone_id, &row.record_id)
                .await
            {
                let message = format!("{} wasn't deleted: {}", row.name, report(&err));
                self.domain_problem(&row.name, message);
                continue;
            }
            let mut tx = self.store.write().await?;
            rows::delete_dns_record(&mut *tx, row.id).await?;
            tx.commit().await?;
            self.moved = true;
        }

        for (name, want) in &wanted {
            let kept = have.get(name);
            if kept.is_some_and(|r| r.content == target && r.service_id == Some(want.service)) {
                continue;
            }
            let id = match kept {
                Some(row) => Some(row.record_id.clone()),
                None => match self.client.find_record(&want.zone, name).await {
                    Err(err) => {
                        self.domain_problem(name, format!("{name}: {}", report(&err)));
                        continue;
                    }
                    Ok(Some(found)) if found.kind != "CNAME" || found.comment != RECORD_COMMENT => {
                        self.domain_problem(
                            name,
                            format!(
                                "{name} already has a {} record Meridian didn't make; delete it in Cloudflare to serve the service there",
                                found.kind
                            ),
                        );
                        continue;
                    }
                    Ok(found) => found.map(|r| r.id),
                },
            };
            let made = match self
                .client
                .put_cname(&want.zone, id.as_deref(), name, target)
                .await
            {
                Ok(made) => made,
                Err(err) => {
                    self.domain_problem(name, format!("{name}: {}", report(&err)));
                    continue;
                }
            };
            let record = NewRecord {
                zone_id: &want.zone,
                name,
                record_id: &made.id,
                content: target,
                service_id: want.service,
            };
            let mut tx = self.store.write().await?;
            rows::put_dns_record(&mut *tx, record, store::now()).await?;
            tx.commit().await?;
            self.moved = true;
        }
        Ok(())
    }
}
