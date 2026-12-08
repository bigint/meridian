//! Takes the changes of finished transactions, in order, and swaps in the world they make.

use std::sync::Arc;
use std::time::Duration;

use meridian_proto::runtime::report;
use sqlx::postgres::PgListener;
use tokio::sync::Notify;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

use super::load::Changed;
use super::{World, Worlds};
use crate::api::AppState;
use crate::live::Hub;
use crate::store::{self, Store};
use crate::tasks::Tasks;

const CHANNEL: &str = "changes";
/// An older transaction with no change of its own may still hold newer ones back, and it sends no
/// notification when it ends.
const LOOK_AGAIN: Duration = Duration::from_millis(100);
/// Notifications only hurry the feed: one whose listener died unseen still catches up this often.
const CATCH_UP_EVERY: Duration = Duration::from_secs(5);
const KEEP: time::Duration = time::Duration::hours(1);
const FORGET_EVERY: Duration = Duration::from_mins(1);
/// Well inside [`KEEP`], so a feed that couldn't read for this long loads afresh before any
/// change it missed is gone.
const RELOAD_AFTER: Duration = Duration::from_mins(30);
const RETRY: Duration = Duration::from_secs(1);

/// Before the first load, so nothing committed after its snapshot goes unheard.
pub async fn listen(store: &Store) -> Result<PgListener, sqlx::Error> {
    let mut listener = PgListener::connect_with(store.read()).await?;
    listener.listen(CHANNEL).await?;
    Ok(listener)
}

pub fn spawn(state: &AppState, listener: PgListener, tasks: &mut Tasks) {
    let group = tasks.group("world");
    let wake = Arc::new(Notify::new());
    group.spawn(hear(listener, wake.clone(), group.token()));
    group.spawn(follow(
        state.store.clone(),
        state.world.clone(),
        state.live.clone(),
        wake,
        group.token(),
    ));
}

/// One wake stands for any number of notifications, so a burst makes one catch-up.
async fn hear(mut listener: PgListener, wake: Arc<Notify>, cancel: CancellationToken) {
    loop {
        let heard = tokio::select! {
            () = cancel.cancelled() => return,
            heard = listener.try_recv() => heard,
        };
        // `Ok(None)` is a connection dropped and made again: what was sent meanwhile is in the table.
        if let Err(err) = heard {
            tracing::warn!(error = report(&err), "world: couldn't hear changes");
            tokio::select! {
                () = cancel.cancelled() => return,
                () = tokio::time::sleep(RETRY) => {}
            }
        }
        wake.notify_one();
    }
}

async fn follow(
    store: Store,
    worlds: Worlds,
    hub: Hub,
    wake: Arc<Notify>,
    cancel: CancellationToken,
) {
    // Its first tick is at once, for what was sent between the listen and now.
    let mut catch_up = tokio::time::interval(CATCH_UP_EVERY);
    catch_up.set_missed_tick_behavior(MissedTickBehavior::Delay);
    let mut forget = tokio::time::interval(FORGET_EVERY);
    forget.set_missed_tick_behavior(MissedTickBehavior::Delay);
    let mut caught_up = Instant::now();
    let mut behind = false;
    loop {
        tokio::select! {
            () = cancel.cancelled() => return,
            _ = forget.tick() => {
                if let Err(err) = store.forget_changes(store::now() - KEEP).await {
                    tracing::warn!(error = report(&err), "world: couldn't forget old changes");
                }
                continue;
            }
            () = wake.notified() => {}
            _ = catch_up.tick() => {}
            () = tokio::time::sleep(LOOK_AGAIN), if behind => {}
        }
        let world = worlds.now();
        let taken = if caught_up.elapsed() > RELOAD_AFTER {
            World::load(&store).await.map(|mut next| {
                next.version = next.version.max(world.version);
                // What moved isn't known.
                hub.everyone();
                (Some(next), true)
            })
        } else {
            take(&store, &world, &hub).await
        };
        match taken {
            Ok((next, more)) => {
                caught_up = Instant::now();
                behind = more;
                if let Some(next) = next {
                    worlds.set(next);
                }
            }
            Err(err) => {
                behind = false;
                tracing::warn!(error = report(&err), "world: couldn't catch up");
            }
        }
    }
}

/// Takes changes only from transactions below every running one, so one that commits late can't
/// leave a change behind the cursor. True if changes remain past the cursor.
async fn take(
    store: &Store,
    world: &World,
    hub: &Hub,
) -> Result<(Option<World>, bool), sqlx::Error> {
    let rows = sqlx::query_as::<_, (i64, String, Option<Uuid>)>(
        "SELECT xid::text::bigint, topic, key FROM changes
           WHERE xid > $1::bigint::text::xid8 AND xid < pg_snapshot_xmin(pg_current_snapshot())
           ORDER BY xid, id",
    )
    .bind(world.version)
    .fetch_all(store.read())
    .await?;
    let next = match rows.last() {
        Some(&(version, ..)) => {
            let mut changed = Changed::default();
            for (_, topic, key) in &rows {
                changed.note(topic, *key);
            }
            let next = world.apply(store, &changed, version).await?;
            hub.publish_here(changed.topics([world, &next]));
            Some(next)
        }
        None => None,
    };
    let cursor = next.as_ref().map_or(world.version, |next| next.version);
    let more = sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM changes WHERE xid > $1::bigint::text::xid8)",
    )
    .bind(cursor)
    .fetch_one(store.read())
    .await?;
    Ok((next, more))
}
