//! Pushes GitHub couldn't deliver, such as while Meridian was down or
//! couldn't be reached: GitHub keeps the App's deliveries three days and
//! sends one again when asked. Meridian asks once at start and then every
//! hour, for every push or installation event none of whose attempts it
//! took, a few times at most each.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::runtime::report;
use time::OffsetDateTime;

use crate::api::AppState;
use crate::githost::{Delivery, GitError};

/// How often failed deliveries are looked for.
pub const REDELIVER_EVERY: Duration = Duration::from_hours(1);
/// How far back: GitHub keeps deliveries three days.
const LOOK_BACK: time::Duration = time::Duration::days(3);
/// The most attempts at one event: after these it is left alone.
const MAX_ATTEMPTS: usize = 3;
/// The most events sent again in one go.
const MAX_REDELIVERIES: usize = 50;
/// The events worth sending again.
const EVENTS: [&str; 3] = ["push", "installation", "installation_repositories"];

/// Asks GitHub to send again what Meridian missed. Without an App it does
/// nothing.
pub async fn redeliver_missed(state: &AppState) -> Result<usize, GitError> {
    if state.git.config().app.is_none() {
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
