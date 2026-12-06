//! Units the host or Docker stopped. A reboot, or Docker stopping, stops
//! every unit's container, and Docker starts again only those whose restart
//! policy tells it to: an `on-failure` unit that stopped cleanly with the
//! host, or a `no` one, would stay down for good. So each unit with no
//! running container whose last container stopped before the Docker daemon
//! that runs now started is started again. One that stopped on its own
//! since stays stopped, as its restart policy has it.

use std::collections::{BTreeSet, HashMap};
use std::path::Path;

use meridian_proto::container::APP_LABEL;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use super::docker::{Engine, State};

/// The host's `/proc`, mounted into meridian-node; its own when it isn't.
const HOST_PROC: &str = "/host/proc";
const OWN_PROC: &str = "/proc";
/// What `/proc/<pid>/stat` counts a process's start in: `USER_HZ`, 100 on
/// every Linux.
const TICKS_PER_SECOND: i64 = 100;
/// Docker's stop time for a container that never stopped is year 1.
const EARLIEST_STOP_YEAR: i32 = 2000;

/// Starts again the last container of each app of `apps` that has none
/// running, when Docker or the host stopped it. Whatever fails is only
/// logged: the next pass tries again.
pub async fn revive(engine: &Engine, apps: &BTreeSet<&str>) {
    if apps.is_empty() {
        return;
    }
    let containers = match engine.list_labelled(APP_LABEL).await {
        Ok(containers) => containers,
        Err(err) => {
            tracing::warn!("look for stopped units: {}", report(&err));
            return;
        }
    };
    let mut up = BTreeSet::new();
    let mut stopped: HashMap<&str, Vec<&str>> = HashMap::new();
    for container in &containers {
        let Some(app) = container
            .labels
            .get(APP_LABEL)
            .map(String::as_str)
            .filter(|app| apps.contains(app))
        else {
            continue;
        };
        match container.state {
            State::Exited => stopped.entry(app).or_default().push(&container.id),
            State::Running | State::Restarting | State::Paused => {
                up.insert(app);
            }
            _ => {}
        }
    }
    stopped.retain(|app, _| !up.contains(app));
    if stopped.is_empty() {
        return;
    }
    let Some(since) = daemon_started().await else {
        tracing::warn!("can't tell when Docker started: units it stopped stay stopped");
        return;
    };
    for (app, ids) in stopped {
        // The one that stopped last is the one that served: an older one
        // stopped when a deploy replaced it.
        let mut last: Option<(OffsetDateTime, &str)> = None;
        for id in ids {
            let finished = match engine.inspect(id).await {
                Ok(Some(details)) => OffsetDateTime::parse(&details.finished_at, &Rfc3339).ok(),
                Ok(None) => None,
                Err(err) => {
                    tracing::warn!(app, "look at a stopped container: {}", report(&err));
                    None
                }
            };
            let Some(finished) = finished.filter(|at| at.year() >= EARLIEST_STOP_YEAR) else {
                continue;
            };
            if last.is_none_or(|(at, _)| at < finished) {
                last = Some((finished, id));
            }
        }
        let Some((finished, id)) = last else {
            continue;
        };
        if finished >= since {
            continue;
        }
        match engine.start(id).await {
            Ok(()) => tracing::info!(
                app,
                "started again: it stopped at {finished} with the host or Docker, which started at {since}"
            ),
            Err(err) => tracing::warn!(app, "start it again: {}", report(&err)),
        }
    }
}

/// When the Docker daemon that runs now started; when no `dockerd` shows,
/// when the host booted, which it started after.
async fn daemon_started() -> Option<OffsetDateTime> {
    tokio::task::spawn_blocking(|| {
        let proc = if Path::new(HOST_PROC).join("stat").exists() {
            HOST_PROC
        } else {
            OWN_PROC
        };
        started(Path::new(proc))
    })
    .await
    .ok()
    .flatten()
}

/// [`daemon_started`], from the `/proc` at `proc`.
fn started(proc: &Path) -> Option<OffsetDateTime> {
    let stat = std::fs::read_to_string(proc.join("stat")).ok()?;
    let boot: i64 = stat
        .lines()
        .find_map(|line| line.strip_prefix("btime "))?
        .trim()
        .parse()
        .ok()?;
    let dockerd = std::fs::read_dir(proc)
        .ok()?
        .flatten()
        .filter(|entry| {
            entry
                .file_name()
                .to_str()
                .is_some_and(|name| name.bytes().all(|b| b.is_ascii_digit()))
        })
        .filter_map(|entry| {
            dockerd_ticks(&std::fs::read_to_string(entry.path().join("stat")).ok()?)
        })
        .min();
    OffsetDateTime::from_unix_timestamp(boot + dockerd.map_or(0, |ticks| ticks / TICKS_PER_SECOND))
        .ok()
}

/// A process's start, in ticks after boot, from its `/proc/<pid>/stat`,
/// when it is `dockerd`. Its name sits in parentheses and may hold any
/// byte, so the fields after it are counted from the last `)`: the start is
/// the 22nd field, the 20th after the name.
fn dockerd_ticks(stat: &str) -> Option<i64> {
    let (head, rest) = stat.rsplit_once(')')?;
    let (_, name) = head.split_once('(')?;
    if name != "dockerd" {
        return None;
    }
    rest.split_whitespace().nth(19)?.parse().ok()
}
