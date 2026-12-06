//! One pass of the reconciler: make or adopt the tunnel, read its status and
//! change its token once a node that had it is removed, hang up the
//! connectors no live node vouches for (a removed node's at once, the live
//! nodes' old ones once they run the new token), then
//! make, point and delete DNS records so that each of every service's
//! domains in a zone the token sees is a CNAME to it; the others are noted
//! as outside, with no record. Records changed or deleted by hand at Cloudflare
//! are put back. A record that fails is a problem of the pass, and the rest
//! go on; only the record Meridian keeps failing to be read or written ends
//! the pass early.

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

/// How long a live node's connector still running the tunnel's old token
/// waits, at most, for its node to run one with the new token: past it, it
/// is hung up as soon as any node's connector with the new one serves. A
/// node busy with a long deploy replaces its connector only once that is
/// done.
const STALE_FOR: time::Duration = time::Duration::minutes(10);
/// Longer than a node's report takes from its look at its connectors
/// (just before it sends) to Meridian taking it: a request's 30 s at most,
/// and the look. So a report Meridian took this long after it found a
/// connector no node reports was looked at after the connector had started,
/// and would carry it were it the reporting node's.
const REPORT_LAG: time::Duration = time::Duration::minutes(1);

/// When the reconciler first found each of the tunnel's connectors that no
/// node reports, by Cloudflare's client id for it, on Meridian's own clock.
pub(super) type Unreported = HashMap<String, OffsetDateTime>;

/// A pass in progress.
pub(super) struct Pass<'a> {
    store: &'a Store,
    vault: &'a Vault,
    settings: Settings,
    client: Client,
    unreported: &'a mut Unreported,
    pub problems: Vec<String>,
    /// The problems that name one domain, by name.
    pub domains: BTreeMap<String, String>,
    /// The domains in no zone the token sees, which get no record.
    pub outside: BTreeSet<String>,
    /// Whether anything a page shows changed.
    pub moved: bool,
}

/// A domain's record as the pass wants it.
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

    /// Gives the tunnel a new secret, so the token a removed node (or one
    /// whose agent token was revoked) had can't connect again, and keeps the
    /// new token for the nodes' desired state. Every connector up now runs
    /// the old token and keeps its connections, so the tunnel keeps serving
    /// while each node replaces its connector: meridian-node starts the one
    /// with the new token beside the old one and stops the old one only once
    /// the new one has connected, so no node's swap leaves a gap, whether or
    /// not the removed node is still up. [`Pass::retire`] hangs up the old
    /// ones left, the removed node's among them. A pass that fails part way
    /// starts over: until the token is kept, no node has the secret it set.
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

    /// Hangs up the tunnel's connectors that no live node runs with the
    /// tunnel's token, telling whose each is by the connector id and token
    /// hash its node reports (see `desired::record`), never by the address
    /// it connects from or when it connected:
    /// - a removed node's, at once: that node has no say any more, and its
    ///   token no longer works once the token changed after it, so it can't
    ///   connect again.
    /// - once a connector a live node reports with the tunnel's token
    ///   serves, so a new token never leaves the tunnel with no connector:
    ///   - a live node's still running an old token, once that node's
    ///     connector with the new one serves (it stops the old one itself as
    ///     soon as the new one connects; this is for one it couldn't), or
    ///     past [`STALE_FOR`] since the token changed;
    ///   - one no node reports, once every live node has reported its
    ///     connectors since it was found so (by [`REPORT_LAG`]), so none of
    ///     them runs it. A node's new connector, whether its pass started
    ///     it, Docker restarted it, or it started while the node couldn't
    ///     reach Meridian, waits for that node's next report however long
    ///     that takes: a node reports its connectors with every report, and
    ///     at least every minute between deploys.
    ///
    /// A connector hung up with the tunnel's token connects again, and is
    /// hung up again until a node reports it.
    async fn retire(
        &mut self,
        row: &TunnelRow,
        tunnel_id: &str,
        tunnel: &Tunnel,
    ) -> Result<(), CloudflareError> {
        let Some(token) = tunnel_token(self.store.read(), Some(self.vault)).await? else {
            return Ok(());
        };
        let current = token_hash(&token);
        // Read before the connectors: a report taken in between then counts
        // only once a later pass reads the connectors it carried.
        let reports = rows::connector_reports(self.store.read()).await?;
        // The earliest of the live nodes' last reports: none while one never
        // reported.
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
        // The nodes whose connector with the tunnel's token serves.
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
        // The live nodes that haven't reported since a connector no node
        // reports was found, long ago.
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

    /// Reads the tunnel's status, and gives the tunnel. A tunnel deleted at
    /// Cloudflare is forgotten, so the next pass makes it again: `None` says
    /// so. A tunnel Cloudflare says isn't there is looked for by name before
    /// it is forgotten, since a new tunnel means a new token on every node.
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
        let wanted = self.wanted(zones).await?;
        let visible: HashSet<&str> = zones.iter().map(|z| z.id.as_str()).collect();
        let mut have = HashMap::new();
        for row in rows::dns_records(self.store.read()).await? {
            if !visible.contains(row.zone_id.as_str()) {
                // Out of the token's reach (another account, or narrower
                // permissions): deleting it would fail on every pass.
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
                        // Deleted at Cloudflare since it was listed: make it
                        // again.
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

    /// Each domain's record as it should be: in the zone the token sees it
    /// in, for its service. A domain with no such zone wants no record, and
    /// is noted as outside.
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

    /// Makes `name`'s CNAME to `target` in `zone`, or takes over the one
    /// Meridian made before it kept it. `Ok(None)` when a record Meridian
    /// didn't make is in the way (a problem of the pass); `Err` is the
    /// problem when Cloudflare refused.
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

    /// Compares the records Meridian keeps with Cloudflare's, one listing
    /// per zone: a record deleted at Cloudflare is forgotten (and so made
    /// again), and the ids of those changed there (pointed elsewhere, or no
    /// longer proxied) are returned, to be put back. A zone that can't be
    /// listed is a problem, and its records are taken as kept.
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

    /// Forgets a record Meridian kept.
    async fn forget(&mut self, row: &DnsRow) -> Result<(), CloudflareError> {
        let mut tx = self.store.write().await?;
        rows::delete_dns_record(&mut *tx, row.id).await?;
        tx.commit().await?;
        self.moved = true;
        Ok(())
    }
}
