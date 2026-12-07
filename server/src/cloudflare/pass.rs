//! Records changed or deleted by hand at Cloudflare are put back; only Meridian's own record failing ends a pass early.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use uuid::Uuid;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use meridian_proto::node::token_hash;
use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::client::RECORD_COMMENT;
use super::client::Tunnel;
use super::rows::{self, DnsRow, NewRecord, ReportedConnector, TunnelRow};
use super::settings::Settings;
use super::{Client, CloudflareError, ORIGIN, Record, Zone, tunnel_target, tunnel_token, zone_for};
use crate::store::{self, Store};
use crate::vault::{Binding, Vault};

/// Past it, a live node's old-token connector is hung up once any new-token connector serves.
const STALE_FOR: time::Duration = time::Duration::minutes(10);
/// Longer than a report takes from its look at the connectors to Meridian taking it: 30 s request plus the look.
const REPORT_LAG: time::Duration = time::Duration::minutes(1);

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

struct Want {
    zone: String,
    service: Uuid,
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

    /// Old connectors keep their connections, and meridian-node stops the old one only once the new one connects, so no gap.
    async fn rotate(&self, tunnel_id: &str) -> Result<(), CloudflareError> {
        let account = &self.settings.account_id;
        let mut secret = [0u8; 32];
        rand::fill(&mut secret);
        self.client
            .set_tunnel_secret(account, tunnel_id, &STANDARD.encode(secret))
            .await?;
        let token = self.client.tunnel_token(account, tunnel_id).await?;
        let sealed = self.vault.seal_str(Binding::TunnelToken, &token)?;
        let mut tx = self.store.write().await?;
        rows::set_tunnel_made(&mut *tx, Some(tunnel_id), Some(&sealed), store::now()).await?;
        tx.commit().await?;
        tracing::info!("cloudflare: the tunnel's token changed after a node lost its access");
        Ok(())
    }

    /// Tells whose each connector is by reported id and token hash, never by address or connect time.
    async fn retire(
        &mut self,
        row: &TunnelRow,
        tunnel_id: &str,
        tunnel: &Tunnel,
    ) -> Result<(), CloudflareError> {
        let Some(token) = tunnel_token(self.store.read(), self.vault).await? else {
            return Ok(());
        };
        let current = token_hash(&token);
        // Read before the connectors: a report taken in between counts only on a later pass.
        let reports = rows::connector_reports(self.store.read()).await?;
        // None while a node never reported.
        let all_reported = reports.iter().map(|&(_, at)| at).min().flatten();
        let reported: HashMap<String, ReportedConnector> = rows::connectors(self.store.read())
            .await?
            .into_iter()
            .collect();
        let connectors = tunnel.connectors();
        let now = store::now();
        self.unreported
            .retain(|id, _| connectors.contains_key(id.as_str()) && !reported.contains_key(id));
        let fresh = |c: &ReportedConnector| c.live && c.token_hash == current;
        let serving: BTreeSet<Uuid> = connectors
            .iter()
            .filter(|&(_, &serves)| serves)
            .filter_map(|(id, _)| reported.get(*id))
            .filter(|c| fresh(c))
            .map(|c| c.server_id)
            .collect();
        let overdue = now - row.updated_at > STALE_FOR;
        let mut hang_up = Vec::new();
        let mut waiting = 0;
        let mut lagging = BTreeSet::new();
        for &id in connectors.keys() {
            let stale = match reported.get(id) {
                Some(c) if fresh(c) => continue,
                Some(c) if !c.live => true,
                Some(c) => !serving.is_empty() && (overdue || serving.contains(&c.server_id)),
                None => {
                    let since = *self.unreported.entry(id.to_owned()).or_insert(now);
                    let vouched = all_reported.is_some_and(|at| at - since >= REPORT_LAG);
                    if !vouched && now - since > STALE_FOR {
                        lagging.extend(
                            reports
                                .iter()
                                .filter(|(_, at)| at.is_none_or(|at| at - since < REPORT_LAG))
                                .map(|(name, _)| name.as_str()),
                        );
                    }
                    !serving.is_empty() && vouched
                }
            };
            if stale {
                hang_up.push(id);
            } else {
                waiting += 1;
            }
        }
        if serving.is_empty() && waiting > 0 && overdue {
            self.problem(format!(
                "No node reports a connector with the tunnel's token that serves, so {waiting} connector(s) no live node runs with it keep serving"
            ));
        } else if !serving.is_empty() && !lagging.is_empty() {
            let names = lagging.into_iter().collect::<Vec<_>>().join(", ");
            self.problem(format!(
                "Connectors no node reports keep serving until every node reports its own; these haven't for a while: {names}"
            ));
        }
        let account = &self.settings.account_id;
        for client_id in &hang_up {
            self.client
                .drop_connector(account, tunnel_id, client_id)
                .await?;
            self.unreported.remove(*client_id);
        }
        if !hang_up.is_empty() {
            tracing::info!(
                connectors = hang_up.len(),
                "cloudflare: hung up the connectors no live node runs with the tunnel's token"
            );
        }
        Ok(())
    }

    /// Named before Cloudflare makes it, so a pass that crashes after finds it by name.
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

    /// A tunnel Cloudflare says is gone is looked for by name first: a new tunnel means a new token on every node.
    async fn check(
        &mut self,
        row: &TunnelRow,
        tunnel_id: &str,
    ) -> Result<Option<Tunnel>, CloudflareError> {
        let account = &self.settings.account_id;
        let found = self.client.get_tunnel(account, tunnel_id).await;
        let gone = match &found {
            Ok(tunnel) => tunnel.deleted(),
            Err(err) if err.is_not_found() => self
                .client
                .find_tunnel(account, &row.name)
                .await
                .is_ok_and(|named| named.is_none_or(|t| t.id != tunnel_id)),
            Err(_) => false,
        };
        if gone {
            self.moved = true;
            let mut tx = self.store.write().await?;
            rows::set_tunnel_made(&mut *tx, None, None, store::now()).await?;
            tx.commit().await?;
            return Ok(None);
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
        Ok(Some(tunnel))
    }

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

    async fn records(&mut self, zones: &[Zone], target: &str) -> Result<(), CloudflareError> {
        let wanted = self.wanted(zones).await?;
        let visible: HashSet<&str> = zones.iter().map(|z| z.id.as_str()).collect();
        let mut have = HashMap::new();
        for row in rows::dns_records(self.store.read()).await? {
            if !visible.contains(row.zone_id.as_str()) {
                // Out of the token's reach: deleting it would fail on every pass.
                self.problem(format!(
                    "{} is in a zone the token can no longer see: delete its record in Cloudflare by hand",
                    row.name
                ));
                self.forget(&row).await?;
                continue;
            }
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
            self.forget(&row).await?;
        }
        let drifted = self.drifted(&mut have, target).await?;

        for (name, want) in &wanted {
            let kept = have.get(name);
            if kept.is_some_and(|r| {
                r.content == target
                    && r.service_id == Some(want.service)
                    && !drifted.contains(&r.record_id)
            }) {
                continue;
            }
            let made = match kept {
                Some(row) => {
                    match self
                        .client
                        .put_cname(&want.zone, Some(&row.record_id), name, target)
                        .await
                    {
                        // Deleted at Cloudflare since it was listed: make it again.
                        Err(err) if err.is_not_found() => {
                            self.forget(row).await?;
                            self.create(name, &want.zone, target).await
                        }
                        Err(err) => Err(format!("{name}: {}", report(&err))),
                        Ok(made) => Ok(Some(made)),
                    }
                }
                None => self.create(name, &want.zone, target).await,
            };
            let made = match made {
                Ok(Some(made)) => made,
                Ok(None) => continue,
                Err(message) => {
                    self.domain_problem(name, message);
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

    async fn wanted(&mut self, zones: &[Zone]) -> Result<BTreeMap<String, Want>, CloudflareError> {
        let mut wanted = BTreeMap::new();
        for domain in rows::domains(self.store.read()).await? {
            let name = domain.name;
            match zone_for(zones, &name) {
                None => {
                    self.outside.insert(name);
                }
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
        Ok(wanted)
    }

    /// `Ok(None)` when a record Meridian didn't make is in the way.
    async fn create(
        &mut self,
        name: &str,
        zone: &str,
        target: &str,
    ) -> Result<Option<Record>, String> {
        let id = match self.client.find_record(zone, name).await {
            Err(err) => return Err(format!("{name}: {}", report(&err))),
            Ok(Some(found)) if found.kind != "CNAME" || found.comment != RECORD_COMMENT => {
                self.domain_problem(
                    name,
                    format!(
                        "{name} already has a {} record Meridian didn't make; delete it in Cloudflare to serve the service there",
                        found.kind
                    ),
                );
                return Ok(None);
            }
            Ok(found) => found.map(|r| r.id),
        };
        self.client
            .put_cname(zone, id.as_deref(), name, target)
            .await
            .map(Some)
            .map_err(|err| format!("{name}: {}", report(&err)))
    }

    /// A zone that can't be listed is a problem, and its records are taken as kept.
    async fn drifted(
        &mut self,
        have: &mut HashMap<String, DnsRow>,
        target: &str,
    ) -> Result<HashSet<String>, CloudflareError> {
        let zones: BTreeSet<String> = have.values().map(|r| r.zone_id.clone()).collect();
        let mut drifted = HashSet::new();
        let mut missing = Vec::new();
        for zone in zones {
            let listed: HashMap<String, Record> = match self.client.list_records(&zone).await {
                Ok(records) => records.into_iter().map(|r| (r.id.clone(), r)).collect(),
                Err(err) => {
                    self.problem(format!(
                        "The records in zone {zone} couldn't be read: {}",
                        report(&err)
                    ));
                    continue;
                }
            };
            for row in have.values().filter(|r| r.zone_id == zone) {
                match listed.get(&row.record_id) {
                    None => missing.push(row.name.clone()),
                    Some(r) if r.kind != "CNAME" || r.content != target || !r.proxied => {
                        drifted.insert(row.record_id.clone());
                    }
                    Some(_) => {}
                }
            }
        }
        for name in missing {
            if let Some(row) = have.remove(&name) {
                self.forget(&row).await?;
            }
        }
        Ok(drifted)
    }

    async fn forget(&mut self, row: &DnsRow) -> Result<(), CloudflareError> {
        let mut tx = self.store.write().await?;
        rows::delete_dns_record(&mut *tx, row.id).await?;
        tx.commit().await?;
        self.moved = true;
        Ok(())
    }
}
