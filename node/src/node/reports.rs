//! Telling Meridian how each unit went, and which tunnel connectors this
//! node runs, so Meridian tells them apart from any other node's.
//! Statuses wait in the state file until Meridian takes them, so none is
//! lost to a restart or an outage, and only a unit's newest status is
//! kept: Meridian keeps only that. Reporting never holds back applying.

use std::collections::VecDeque;

use meridian_proto::node::{Connector, Report, UnitReport, UnitStatus};
use meridian_proto::runtime::report;

use super::api::ReportError;
use super::reconcile::Node;
use super::state::StateError;
use super::tunnel;

/// The most units in one post: each error is at most 4 KiB, so a post
/// stays well under what Meridian reads.
const MAX_REPORT_UNITS: usize = 40;

impl Node {
    /// Records a unit's status to send, with the address of the container
    /// that serves it, replacing any older one of it. The caller saves the
    /// state.
    pub(super) fn record(
        &mut self,
        key: &str,
        deployment: i64,
        fingerprint: &str,
        status: UnitStatus,
        error: &str,
        address: &str,
    ) {
        self.state.unsent.insert(
            key.to_owned(),
            UnitReport {
                key: key.to_owned(),
                deployment,
                fingerprint: fingerprint.to_owned(),
                status,
                error: error.to_owned(),
                address: address.to_owned(),
            },
        );
    }

    /// Looks again at which tunnel connectors run, so the next report
    /// carries them when they changed: a connector started, stopped or
    /// replaced, or restarted by Docker, which makes it a new connector to
    /// Cloudflare. One that can't be looked at is only logged; the next
    /// pass looks again.
    pub(super) async fn note_connectors(&mut self) {
        match tunnel::running(&self.engine, &self.state.connectors).await {
            Ok(running) if running != self.state.connectors => {
                self.state.connectors = running;
                self.state.connectors_sent = false;
            }
            Ok(_) => {}
            Err(err) => tracing::warn!("tunnel connectors: {}", report(&err)),
        }
    }

    /// Sends every unsent status, in posts of at most
    /// [`MAX_REPORT_UNITS`], and forgets each one Meridian took. A failed
    /// post leaves the rest for the next pass, or for after Meridian's
    /// Retry-After. A post Meridian refuses as invalid is sent again a unit
    /// at a time, and a unit refused on its own is dropped, so one bad
    /// status never holds back the others. Fails only when the state can't
    /// be saved.
    pub(super) async fn flush(&mut self) -> Result<(), StateError> {
        let pending = !self.state.unsent.is_empty()
            || (!self.state.proxy_sent && !self.state.proxy.is_empty())
            || !self.state.connectors_sent;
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
        while let Some(batch) = batches.pop_front() {
            let sent = Report {
                units: batch
                    .iter()
                    .filter_map(|key| self.state.unsent.get(key).cloned())
                    .collect(),
                proxy: self.state.proxy.clone(),
                connectors: self.connectors(),
            };
            let posted = self
                .shutdown
                .run_until_cancelled(self.api.report(&sent))
                .await;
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
            if sent.connectors == self.connectors() {
                self.state.connectors_sent = true;
            }
        }
        self.store.save(&self.state).await
    }

    /// The connectors to report: those [`Node::note_connectors`] last found.
    fn connectors(&self) -> Vec<Connector> {
        self.state
            .connectors
            .iter()
            .map(|running| running.connector.clone())
            .collect()
    }
}

/// `<key> <status>` of each unit in `report`, for the log.
fn statuses(report: &Report) -> String {
    report
        .units
        .iter()
        .map(|unit| format!("{} {}", unit.key, unit.status))
        .collect::<Vec<_>>()
        .join(", ")
}
