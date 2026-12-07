// Runs at the end of a pass, when no deploy sits between pulling an image and creating its container.

use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::Instant;

use super::reconcile::Node;

const SWEEP_EVERY: Duration = Duration::from_hours(24);
pub(super) const SWEEP_FIRST: Duration = Duration::from_mins(10);

impl Node {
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
