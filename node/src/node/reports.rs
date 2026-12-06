//! Telling Meridian how each unit went, and which tunnel connectors this
//! node runs, so Meridian tells them apart from any other node's.
//! Statuses wait in the state file until Meridian takes them, so none is
//! lost to a restart or an outage, and only a unit's newest status is
//! kept: Meridian keeps only that. Reporting never holds back applying.
//!
//! Every report carries the connectors as they run when it is sent, looked
//! at just before, and between deploys a node reports them at least every
//! [`CONNECTORS_EVERY`] even when nothing else is to be sent: Meridian
//! hangs up a connector no node reports only once every live node has
//! reported since it found it, so one this node started (or Docker
//! restarted) waits for this node's next report, however long that takes.
//! Every report also carries what Tailscale last said of this server, asked
//! at most every [`TAILSCALE_EVERY`]: its tailnet address, and whether the
//! tailnet routes this node's subnet to it.

use std::collections::VecDeque;
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{Connector, Report, UnitReport, UnitStatus};
use meridian_proto::runtime::report;

use super::api::ReportError;
use super::reconcile::Node;
use super::state::StateError;
use super::tunnel;
use crate::network::tailscale;

/// The most units in one post: each error is at most 4 KiB, so a post
/// stays well under what Meridian reads.
const MAX_REPORT_UNITS: usize = 40;
/// How often the connectors are reported when they didn't change, so
/// Meridian knows this node has none it doesn't report.
const CONNECTORS_EVERY: Duration = Duration::from_secs(60);
/// How often Tailscale is asked how this server stands.
const TAILSCALE_EVERY: Duration = Duration::from_secs(30);

impl Node {
    /// Records a unit's status to send, with the address of the container
    /// that serves it, replacing any older one of it. The caller saves the
    /// state.
    pub(super) fn record(
        &mut self,
        key: &str,
        deployment: Uuid,
        status: UnitStatus,
        error: &str,
        address: &str,
    ) {
        self.state.unsent.insert(
            key.to_owned(),
            UnitReport {
                key: key.to_owned(),
                deployment,
                status,
                error: error.to_owned(),
                address: address.to_owned(),
            },
        );
    }

    /// Looks at which tunnel connectors run now, for a report to carry:
    /// each start of one, Docker's own restarts included, is a new
    /// connector to Cloudflare. `None` when they can't be looked at, which
    /// is only logged: the report then carries none, and Meridian keeps
    /// what it had.
    async fn note_connectors(&mut self) -> Option<Vec<Connector>> {
        match tunnel::running(&self.engine, &self.state.connectors).await {
            Ok(running) => {
                self.state.connectors = running;
                Some(
                    self.state
                        .connectors
                        .iter()
                        .map(|running| running.connector.clone())
                        .collect(),
                )
            }
            Err(err) => {
                tracing::warn!("tunnel connectors: {}", report(&err));
                None
            }
        }
    }

    /// Asks Tailscale how this server stands, unless it was asked within
    /// [`TAILSCALE_EVERY`]. Not knowing is no error: a report then says
    /// nothing of it, and Meridian keeps what it had.
    async fn note_tailscale(&mut self) {
        if self
            .tailscale_at
            .is_some_and(|at| at.elapsed() < TAILSCALE_EVERY)
        {
            return;
        }
        self.tailscale_at = Some(tokio::time::Instant::now());
        self.tailscale = tailscale::status().await;
    }

    /// Sends every unsent status, in posts of at most
    /// [`MAX_REPORT_UNITS`], and forgets each one Meridian took. A failed
    /// post leaves the rest for the next pass, or for after Meridian's
    /// Retry-After. A post Meridian refuses as invalid is sent again a unit
    /// at a time, and a unit refused on its own is dropped, so one bad
    /// status never holds back the others. Fails only when the state can't
    /// be saved.
    pub(super) async fn flush(&mut self) -> Result<(), StateError> {
        self.note_tailscale().await;
        let subnet = self
            .offline
            .as_deref()
            .map(|offline| offline.subnet.as_str())
            .filter(|subnet| !subnet.is_empty());
        let tailnet_ip = self
            .tailscale
            .as_ref()
            .and_then(|status| status.ip)
            .map_or_default(|ip| ip.to_string());
        let subnet_routed = self
            .tailscale
            .as_ref()
            .zip(subnet)
            .map(|(status, subnet)| status.routes_subnet(subnet));
        let mut connectors = self.note_connectors().await;
        let connectors_due = connectors.as_ref().is_some_and(|running| {
            self.connectors_sent
                .as_ref()
                .is_none_or(|(sent, at)| sent != running || at.elapsed() >= CONNECTORS_EVERY)
        });
        let pending = !self.state.unsent.is_empty()
            || (!self.state.proxy_sent && !self.state.proxy.is_empty())
            || connectors_due;
        let paused = self
            .reports_paused_until
            .is_some_and(|until| tokio::time::Instant::now() < until);
        if !pending || self.reports_held || paused {
            return self.store.save(&self.state).await;
        }

        let keys: Vec<String> = self.state.unsent.keys().cloned().collect();
        let mut batches: VecDeque<Vec<String>> = keys
            .chunks(MAX_REPORT_UNITS)
            .map(<[String]>::to_vec)
            .collect();
        if batches.is_empty() {
            // The proxy's listener and the connectors alone.
            batches.push_back(Vec::new());
        }
        let mut first = true;
        while let Some(batch) = batches.pop_front() {
            // Looked at again before each later post, so the connectors a
            // post carries are never older than the post.
            if !std::mem::take(&mut first) {
                connectors = self.note_connectors().await;
            }
            let sent = Report {
                units: batch
                    .iter()
                    .filter_map(|key| self.state.unsent.get(key).cloned())
                    .collect(),
                proxy: self.state.proxy.clone(),
                tailnet_name: self.tailnet_name.clone(),
                tailnet_ip: tailnet_ip.clone(),
                subnet_routed,
                connectors: connectors.clone(),
            };
            let posted = self
                .shutdown
                .run_until_cancelled(self.api.report(&sent))
                .await;
            let took = matches!(posted, Some(Ok(())));
            match posted {
                // Stopping: what is unsent stays for the next run.
                None => break,
                Some(Ok(())) => {}
                Some(Err(ReportError::Rejected { .. })) if batch.len() > 1 => {
                    // Find the bad one: the others go through on their own.
                    for key in batch.into_iter().rev() {
                        batches.push_front(vec![key]);
                    }
                    continue;
                }
                Some(Err(err @ ReportError::Rejected { .. })) => {
                    tracing::warn!(
                        "report {} refused, dropped: {}",
                        statuses(&sent),
                        report(&err)
                    );
                }
                Some(Err(err)) => {
                    self.reports_held = true;
                    if let ReportError::RetryAfter { after } = err {
                        self.reports_paused_until = Some(tokio::time::Instant::now() + after);
                    }
                    tracing::warn!("report {}: {}", statuses(&sent), report(&err));
                    break;
                }
            }
            for unit in &sent.units {
                // A newer status recorded meanwhile stays to be sent.
                if self.state.unsent.get(&unit.key) == Some(unit) {
                    self.state.unsent.remove(&unit.key);
                }
            }
            if sent.proxy == self.state.proxy {
                self.state.proxy_sent = true;
            }
            if took && let Some(connectors) = sent.connectors {
                self.connectors_sent = Some((connectors, tokio::time::Instant::now()));
            }
        }
        self.store.save(&self.state).await
    }
}

/// `<key> <status>` of each unit in `report`, for the log; a report of no
/// unit carries only the proxy's listener and the tunnel connectors.
fn statuses(report: &Report) -> String {
    if report.units.is_empty() {
        return "of the proxy and tunnel connectors".to_owned();
    }
    report
        .units
        .iter()
        .map(|unit| format!("{} {}", unit.key, unit.status))
        .collect::<Vec<_>>()
        .join(", ")
}
