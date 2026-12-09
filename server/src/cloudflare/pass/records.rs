use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};

use meridian_proto::runtime::report;
use uuid::Uuid;

use super::Pass;
use crate::cloudflare::client::RECORD_COMMENT;
use crate::cloudflare::rows::{self, DnsRow, NewRecord};
use crate::cloudflare::{CloudflareError, Record, Zone, zone_for};
use crate::store;

struct Want {
    zone: String,
    service: Uuid,
    target: String,
}

impl Pass<'_> {
    /// `targets` is each region's tunnel, and never empty; `serving` those a connector is connected to.
    pub(super) async fn records(
        &mut self,
        zones: &[Zone],
        targets: &BTreeMap<String, String>,
        serving: &BTreeMap<String, String>,
    ) -> Result<(), CloudflareError> {
        let wanted = self.wanted(zones, targets, serving).await?;
        let mut have = self.kept(zones, &wanted).await?;
        let drifted = self.drifted(&mut have, &wanted).await?;

        for (name, want) in &wanted {
            let target = want.target.as_str();
            self.targets.insert(name.clone(), want.target.clone());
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

    async fn kept(
        &mut self,
        zones: &[Zone],
        wanted: &BTreeMap<String, Want>,
    ) -> Result<HashMap<String, DnsRow>, CloudflareError> {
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
        Ok(have)
    }

    /// The regions the service runs in, its first node's first.
    fn regions_of(&self, service: Uuid) -> Vec<String> {
        let mut nodes = self.world.targets.of(service).to_vec();
        nodes.sort_unstable();
        nodes
            .iter()
            .filter_map(|id| self.world.server(*id))
            .map(crate::servers::Server::region)
            .collect()
    }

    async fn wanted(
        &mut self,
        zones: &[Zone],
        targets: &BTreeMap<String, String>,
        serving: &BTreeMap<String, String>,
    ) -> Result<BTreeMap<String, Want>, CloudflareError> {
        let pointed: HashMap<String, String> = rows::dns_records(self.store.read())
            .await?
            .into_iter()
            .map(|row| (row.name, row.content))
            .collect();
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
                    let regions = self.regions_of(domain.service_id);
                    let now = pointed.get(&name).map(String::as_str);
                    let Some(target) = choose(&regions, serving, targets, now) else {
                        continue;
                    };
                    let want = Want {
                        zone: zone.id.clone(),
                        service: domain.service_id,
                        target,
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
        wanted: &BTreeMap<String, Want>,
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
                let target = wanted.get(&row.name).map(|w| w.target.as_str());
                match listed.get(&row.record_id) {
                    None => missing.push(row.name.clone()),
                    Some(r)
                        if r.kind != "CNAME"
                            || Some(r.content.as_str()) != target
                            || !r.proxied =>
                    {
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

/// The tunnel a domain points at. Only a tunnel a connector is connected to takes it over, so a
/// domain never moves to a tunnel nothing serves yet, such as a new region's before its first
/// edge connects; the tunnel of a region the service runs in is preferred. While no tunnel is
/// connected, a domain stays where it points, and a new one points at its region's tunnel.
fn choose(
    regions: &[String],
    serving: &BTreeMap<String, String>,
    all: &BTreeMap<String, String>,
    now: Option<&str>,
) -> Option<String> {
    let first_of = |tunnels: &BTreeMap<String, String>| {
        regions
            .iter()
            .find_map(|region| tunnels.get(region))
            .or_else(|| tunnels.values().next())
            .cloned()
    };
    if !serving.is_empty() {
        return first_of(serving);
    }
    now.map(str::to_owned).or_else(|| first_of(all))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tunnels(regions: &[&str]) -> BTreeMap<String, String> {
        regions
            .iter()
            .map(|region| ((*region).to_owned(), format!("{region}.tunnel")))
            .collect()
    }

    fn regions(regions: &[&str]) -> Vec<String> {
        regions.iter().map(|region| (*region).to_owned()).collect()
    }

    #[test]
    fn a_domain_points_at_its_services_region_when_that_tunnel_serves() {
        let all = tunnels(&["eu", "us"]);
        let chosen = choose(&regions(&["us"]), &all, &all, Some("eu.tunnel"));
        assert_eq!(chosen.as_deref(), Some("us.tunnel"));
    }

    #[test]
    fn a_domain_whose_region_has_no_connected_edge_points_at_one_that_has() {
        let all = tunnels(&["eu", "us"]);
        let serving = tunnels(&["eu"]);
        let chosen = choose(&regions(&["us"]), &serving, &all, Some("us.tunnel"));
        assert_eq!(chosen.as_deref(), Some("eu.tunnel"));
    }

    #[test]
    fn a_domain_stays_where_it_points_while_no_tunnel_serves() {
        let all = tunnels(&["eu", "us"]);
        let serving = BTreeMap::new();
        let chosen = choose(&regions(&["us"]), &serving, &all, Some("eu.tunnel"));
        assert_eq!(chosen.as_deref(), Some("eu.tunnel"));
    }

    #[test]
    fn a_domain_never_moves_to_a_new_tunnel_before_it_connects() {
        // A new region's first edge: its tunnel exists but no connector has registered yet.
        let all = tunnels(&["eu", "us"]);
        let serving = tunnels(&["eu"]);
        let chosen = choose(&regions(&["us", "eu"]), &serving, &all, Some("eu.tunnel"));
        assert_eq!(chosen.as_deref(), Some("eu.tunnel"));
    }

    #[test]
    fn a_new_domain_with_nothing_connected_yet_points_at_its_region() {
        let all = tunnels(&["eu", "us"]);
        let chosen = choose(&regions(&["us"]), &BTreeMap::new(), &all, None);
        assert_eq!(chosen.as_deref(), Some("us.tunnel"));
    }

    #[test]
    fn a_new_domain_of_a_service_that_runs_nowhere_yet_points_at_a_serving_tunnel() {
        let all = tunnels(&["eu", "us"]);
        let serving = tunnels(&["us"]);
        let chosen = choose(&[], &serving, &all, None);
        assert_eq!(chosen.as_deref(), Some("us.tunnel"));
    }

    #[test]
    fn a_domain_left_on_a_tunnel_of_a_region_with_no_edges_moves_once_another_serves() {
        let all = tunnels(&["us"]);
        let chosen = choose(&regions(&["eu"]), &all, &all, Some("eu.tunnel"));
        assert_eq!(chosen.as_deref(), Some("us.tunnel"));
    }
}
