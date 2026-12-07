//! The daily sweep: deletes the images no tag names and no container uses,
//! stopped ones included. Meridian runs its units' images by digest, so the
//! image a deploy cut short left behind, by a crash or a restart, has no
//! tag; an image with a tag may be the host's own, and stays. It runs at
//! the end of a pass, when no deploy of this node is between pulling an
//! image and making its container.

use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::Instant;

use super::reconcile::Node;

/// How often the node sweeps.
const SWEEP_EVERY: Duration = Duration::from_hours(24);
/// How long after it starts the node first sweeps.
pub(super) const SWEEP_FIRST: Duration = Duration::from_mins(10);

impl Node {
    /// Sweeps when it is due. Whatever fails is only logged: the next
    /// sweep tries again.
    pub(super) async fn sweep(&mut self) {
        if Instant::now() < self.sweep_at {
            return;
        }
        self.sweep_at = Instant::now() + SWEEP_EVERY;
        let images = match self.engine.unused_untagged().await {
            Ok(images) => images,
            Err(err) => {
                tracing::warn!("sweep: {}", report(&err));
                return;
            }
        };
        let mut removed = 0;
        for image in images {
            if self.shutdown.is_cancelled() {
                break;
            }
            match self.engine.remove_image(&image).await {
                Ok(()) => removed += 1,
                Err(err) => tracing::warn!("sweep: {}", report(&err)),
            }
        }
        if removed > 0 {
            tracing::info!("sweep: removed {removed} unused images");
        }
    }
}
