// Docker restarts only some policies after a reboot, so restart units stopped before the current dockerd started.

use std::collections::{BTreeSet, HashMap};
use std::path::Path;

use meridian_proto::container::APP_LABEL;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use super::docker::{Engine, State, Summary};

const HOST_PROC: &str = "/host/proc";
const OWN_PROC: &str = "/proc";
// `USER_HZ`, 100 on every Linux.
const TICKS_PER_SECOND: i64 = 100;
// Docker reports year 1 for a container that never stopped.
const EARLIEST_STOP_YEAR: i32 = 2000;

pub async fn revive(engine: &Engine, apps: &BTreeSet<&str>, containers: &[Summary]) {
    if apps.is_empty() {
        return;
    }
    let mut up = BTreeSet::new();
    let mut stopped: HashMap<&str, Vec<&str>> = HashMap::new();
    for container in containers {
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
        // The last to stop is the one that served; older ones were replaced by deploys.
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

// The name may hold any byte, so fields are counted after the last `)`; the start is field 22.
fn dockerd_ticks(stat: &str) -> Option<i64> {
    let (head, rest) = stat.rsplit_once(')')?;
    let (_, name) = head.split_once('(')?;
    if name != "dockerd" {
        return None;
    }
    rest.split_whitespace().nth(19)?.parse().ok()
}
