use std::collections::{BTreeSet, HashMap};

use meridian_proto::node::token_hash;
use uuid::Uuid;

use super::Pass;
use crate::cloudflare::client::Tunnel;
use crate::cloudflare::rows::{self, ReportedConnector, TunnelRow};
use crate::cloudflare::{CloudflareError, open_tunnel_token};
use crate::store;

/// Past it, a live node's old-token connector is hung up once any new-token connector serves.
const STALE_FOR: time::Duration = time::Duration::minutes(10);
/// Longer than a report takes from its look at the connectors to Meridian taking it: 30 s request plus the look.
const REPORT_LAG: time::Duration = time::Duration::minutes(1);

impl Pass<'_> {
    /// Tells whose each connector is by reported id and token hash, never by address or connect time.
    pub(super) async fn retire(
        &mut self,
        row: &TunnelRow,
        tunnel_id: &str,
        tunnel: &Tunnel,
    ) -> Result<(), CloudflareError> {
        let Some(sealed) = &row.token else {
            return Ok(());
        };
        let token = open_tunnel_token(self.vault, sealed)?;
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
        let mut unreported = self.unreported.remove(&row.region).unwrap_or_default();
        unreported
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
                    let since = *unreported.entry(id.to_owned()).or_insert(now);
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
        self.still_serving(&row.region, &serving, waiting, overdue, lagging);
        let done = self.hang_up(tunnel_id, &hang_up, &mut unreported).await;
        self.unreported.insert(row.region.clone(), unreported);
        done
    }

    fn still_serving(
        &mut self,
        region: &str,
        serving: &BTreeSet<Uuid>,
        waiting: usize,
        overdue: bool,
        lagging: BTreeSet<&str>,
    ) {
        if serving.is_empty() && waiting > 0 && overdue {
            self.problem(format!(
                "No node reports a connector with the token of the tunnel for {region} that serves, so {waiting} connector(s) no live node runs with it keep serving"
            ));
        } else if !serving.is_empty() && !lagging.is_empty() {
            let names = lagging.into_iter().collect::<Vec<_>>().join(", ");
            self.problem(format!(
                "Connectors of the tunnel for {region} that no node reports keep serving until every node reports its own; these haven't for a while: {names}"
            ));
        }
    }

    async fn hang_up(
        &mut self,
        tunnel_id: &str,
        hang_up: &[&str],
        unreported: &mut HashMap<String, time::OffsetDateTime>,
    ) -> Result<(), CloudflareError> {
        let account = &self.settings.account_id;
        for client_id in hang_up {
            self.client
                .drop_connector(account, tunnel_id, client_id)
                .await?;
            unreported.remove(*client_id);
        }
        if !hang_up.is_empty() {
            tracing::info!(
                connectors = hang_up.len(),
                "cloudflare: hung up the connectors no live node runs with the tunnel's token"
            );
        }
        Ok(())
    }
}
