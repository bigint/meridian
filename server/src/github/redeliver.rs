use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::runtime::report;
use time::OffsetDateTime;

use crate::api::AppState;
use crate::githost::{Delivery, GitError};

pub const REDELIVER_EVERY: Duration = Duration::from_hours(1);
// GitHub keeps deliveries three days.
const LOOK_BACK: time::Duration = time::Duration::days(3);
const MAX_ATTEMPTS: usize = 3;
const MAX_REDELIVERIES: usize = 50;
const EVENTS: [&str; 3] = ["push", "installation", "installation_repositories"];

pub async fn redeliver_missed(state: &AppState) -> Result<usize, GitError> {
    if state.git.app().is_none() {
        return Ok(0);
    }
    let since = OffsetDateTime::now_utc() - LOOK_BACK;
    let deliveries = state.git.deliveries(since).await?;
    let mut by_event: HashMap<&str, Vec<&Delivery>> = HashMap::new();
    for delivery in deliveries
        .iter()
        .filter(|d| EVENTS.contains(&d.event.as_str()))
    {
        by_event.entry(&delivery.guid).or_default().push(delivery);
    }
    let mut missed: Vec<&Delivery> = by_event
        .into_values()
        .filter(|attempts| attempts.len() < MAX_ATTEMPTS && !attempts.iter().any(|d| d.delivered()))
        .filter_map(|attempts| attempts.into_iter().max_by_key(|d| d.delivered_at))
        .collect();
    // Oldest first, so pushes to one branch arrive in order.
    missed.sort_by_key(|d| d.delivered_at);
    let mut sent = 0;
    for delivery in missed.into_iter().take(MAX_REDELIVERIES) {
        match state.git.redeliver(delivery.id).await {
            Ok(()) => sent += 1,
            Err(err) => {
                tracing::warn!(
                    delivery = delivery.guid,
                    error = report(&err),
                    "ask GitHub to send a delivery again"
                );
            }
        }
    }
    Ok(sent)
}
