use std::collections::VecDeque;
use std::net::{IpAddr, Ipv4Addr, UdpSocket};
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{Connector, Report, UnitReport, UnitStatus, mesh};
use meridian_proto::runtime::report;

use super::api::ReportError;
use super::reconcile::Node;
use super::state::StateError;
use super::tunnel;

// Each error is at most 4 KiB, so a post stays well under what Meridian reads.
const MAX_REPORT_UNITS: usize = 40;
// Sent even unchanged, so Meridian knows this node has no connector it doesn't report.
const CONNECTORS_EVERY: Duration = Duration::from_secs(60);
const LAN_EVERY: Duration = Duration::from_secs(30);

impl Node {
    pub(super) fn record(
        &mut self,
        key: &str,
        deployment: Uuid,
        status: UnitStatus,
        error: Option<&str>,
        address: Option<&str>,
    ) {
        self.state.unsent.insert(
            key.to_owned(),
            UnitReport {
                key: key.to_owned(),
                deployment,
                status,
                error: error.map(str::to_owned),
                address: address.map(str::to_owned),
            },
        );
    }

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

    async fn note_network(&mut self) {
        if self.lan_at.is_some_and(|at| at.elapsed() < LAN_EVERY) {
            return;
        }
        self.lan_at = Some(tokio::time::Instant::now());
        self.lan = lan().map(|ip| ip.to_string());
        // Kept as it was when wg can't say, so a hiccup sends nothing.
        if let Ok(seen) = self.firewall.peers_from().await {
            self.peers_from = seen;
        }
    }

    // A refused post is resent one unit at a time, so one bad status never holds back the rest.
    pub(super) async fn flush(&mut self) -> Result<(), StateError> {
        self.note_network().await;
        let mut connectors = self.note_connectors().await;
        if !self.pending(connectors.as_deref()) || self.reports_held {
            return self.store.save(&self.state).await;
        }

        let mut batches = self.batches();
        let mut first = true;
        while let Some(batch) = batches.pop_front() {
            // Looked at again before each later post, so its connectors are never stale.
            if !std::mem::take(&mut first) {
                connectors = self.note_connectors().await;
            }
            let sent = Report {
                units: batch
                    .iter()
                    .filter_map(|key| self.state.unsent.get(key).cloned())
                    .collect(),
                proxy: self.state.proxy.clone(),
                lan: self.lan.clone(),
                connectors: connectors.clone(),
                peers_from: self.peers_from.clone(),
            };
            let posted = self
                .shutdown
                .run_until_cancelled(self.api.report(&sent))
                .await;
            let took = matches!(posted, Some(Ok(())));
            match posted {
                // Stopping: the rest stays for the next run.
                None => break,
                Some(Ok(())) => {}
                Some(Err(ReportError::Rejected { .. })) if batch.len() > 1 => {
                    // Find the bad one; the others go through on their own.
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
                    tracing::warn!("report {}: {}", statuses(&sent), report(&err));
                    break;
                }
            }
            self.sent(sent, took);
        }
        self.store.save(&self.state).await
    }

    fn pending(&self, connectors: Option<&[Connector]>) -> bool {
        let connectors_due = connectors.is_some_and(|running| {
            self.connectors_sent
                .as_ref()
                .is_none_or(|(sent, at)| sent != running || at.elapsed() >= CONNECTORS_EVERY)
        });
        !self.state.unsent.is_empty()
            || (!self.state.proxy_sent && self.state.proxy.is_some())
            || connectors_due
            || self.peers_from != self.peers_from_sent
    }

    fn batches(&self) -> VecDeque<Vec<String>> {
        let keys: Vec<String> = self.state.unsent.keys().cloned().collect();
        let mut batches: VecDeque<Vec<String>> = keys
            .chunks(MAX_REPORT_UNITS)
            .map(<[String]>::to_vec)
            .collect();
        if batches.is_empty() {
            // An empty post still carries the proxy's listener and the connectors.
            batches.push_back(Vec::new());
        }
        batches
    }

    fn sent(&mut self, sent: Report, took: bool) {
        for unit in &sent.units {
            // A newer status recorded meanwhile stays to be sent.
            if self.state.unsent.get(&unit.key) == Some(unit) {
                self.state.unsent.remove(&unit.key);
            }
        }
        if sent.proxy == self.state.proxy {
            self.state.proxy_sent = true;
        }
        if took {
            self.peers_from_sent = sent.peers_from;
        }
        if took && let Some(connectors) = sent.connectors {
            self.connectors_sent = Some((connectors, tokio::time::Instant::now()));
        }
    }
}

/// The private address this server's traffic to the internet leaves from, which a server behind
/// the same NAT dials; none on a server with a public address. Connecting a UDP socket sends nothing.
fn lan() -> Option<Ipv4Addr> {
    let socket = UdpSocket::bind((Ipv4Addr::UNSPECIFIED, 0)).ok()?;
    socket.connect((Ipv4Addr::new(1, 1, 1, 1), 53)).ok()?;
    match socket.local_addr().ok()?.ip() {
        IpAddr::V4(ip) => mesh::lan(&ip.to_string()),
        IpAddr::V6(_) => None,
    }
}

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
