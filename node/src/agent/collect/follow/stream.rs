use std::sync::Arc;
use std::time::Duration;

use meridian_proto::agent::line::LineStream;
use meridian_proto::agent::telemetry::{LogRow, LogStream, Row};
use meridian_proto::runtime::report;
use time::format_description::well_known::Rfc3339;
use time::{OffsetDateTime, UtcOffset};
use tokio::sync::watch;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use super::state::{SharedMarks, Source, StreamState};
use crate::agent::collect::positions::Positions;
use crate::agent::collect::requests::{Requests, Targets, Verdict};
use crate::agent::collect::shipper::Shipper;
use crate::agent::containers::short;
use crate::docker::{Details, DockerError, Engine, Line, LogError, LogsFrom, State};

const MAX_LOOKBACK: time::Duration = time::Duration::HOUR;
/// Lines printed at once can be stamped just before Docker records the start.
const START_SLACK: time::Duration = time::Duration::SECOND;
const FOLLOW_RETRY: Duration = Duration::from_secs(60);

pub(super) struct StreamContext {
    pub(super) docker: Engine,
    pub(super) shipper: Shipper,
    pub(super) positions: Positions,
    pub(super) targets: watch::Receiver<Arc<Targets>>,
    pub(super) stop: CancellationToken,
}

pub(super) async fn follow(
    cx: StreamContext,
    id: String,
    source: Source,
    marks: SharedMarks,
    mut state: StreamState,
) -> StreamState {
    state.drained = false;
    let Some(after) = start_after(&cx, &id, source, &mut state).await else {
        return state;
    };

    let mut reader = cx.docker.logs(&id, true, LogsFrom::After(after));
    let mut requests = match source {
        Source::Http => Some(Requests::new(cx.docker.clone(), cx.targets.clone())),
        Source::Logs(_) => None,
    };
    let opened = Instant::now();
    let broke = loop {
        let next = tokio::select! {
            () = cx.stop.cancelled() => return state,
            next = reader.next() => next,
        };
        let line = match next {
            None => break None,
            Some(Err(LogError::Open(err))) => {
                failed(&mut state, &id, source, "cannot open the log stream", &err);
                return state;
            }
            Some(Err(LogError::Broke(err))) => break Some(err),
            Some(Ok(line)) => line,
        };
        // Shipped before, or nothing to file it under.
        let Some(at) = line.at.filter(|at| *at > after) else {
            continue;
        };
        state.last = state.last.max(Some(at));
        if !ship_line(&cx, &id, source, &marks, requests.as_mut(), &line, at).await {
            return state;
        }
    };
    // A stream that ran a while clears the last warning.
    if opened.elapsed() >= FOLLOW_RETRY {
        state.warned = false;
    }
    if let Some(err) = &broke {
        failed(&mut state, &id, source, "the log stream broke", err);
    }
    state.drained = broke.is_none() && stopped(&cx, &id).await;
    state
}

async fn start_after(
    cx: &StreamContext,
    id: &str,
    source: Source,
    state: &mut StreamState,
) -> Option<OffsetDateTime> {
    let inspected = tokio::select! {
        () = cx.stop.cancelled() => return None,
        inspected = cx.docker.inspect(id) => inspected,
    };
    let inspected = match inspected {
        Ok(inspected) => inspected?,
        Err(err) => {
            failed(state, id, source, "cannot inspect the container", &err);
            return None;
        }
    };
    Some(
        state
            .last
            .max(cx.positions.get(id))
            .unwrap_or_else(|| start_point(&inspected)),
    )
}

async fn ship_line(
    cx: &StreamContext,
    id: &str,
    source: Source,
    marks: &SharedMarks,
    requests: Option<&mut Requests>,
    line: &Line,
    at: OffsetDateTime,
) -> bool {
    let ts = at.to_offset(UtcOffset::UTC);
    match (source, requests) {
        (Source::Logs(ids), _) => {
            let row = LogRow {
                ts,
                container: id.to_owned(),
                ids,
                stream: match line.stream {
                    LineStream::Out => LogStream::Stdout,
                    LineStream::Err => LogStream::Stderr,
                },
                message: line.message.clone(),
            };
            ship(cx, id, marks, Verdict::Ship(row), at).await
        }
        (Source::Http, Some(requests)) => {
            let verdict = requests.row(ts, &line.message).await;
            ship(cx, id, marks, verdict, at).await
        }
        (Source::Http, None) => true,
    }
}

async fn ship<R: Row>(
    cx: &StreamContext,
    id: &str,
    marks: &SharedMarks,
    verdict: Verdict<R>,
    at: OffsetDateTime,
) -> bool {
    match verdict {
        Verdict::Drop => {
            cx.shipper.dropped(R::TABLE, 1);
            marks.pass(at);
        }
        Verdict::Skip => marks.pass(at),
        Verdict::Ship(row) => {
            marks.queue(at);
            tokio::select! {
                () = cx.stop.cancelled() => return false,
                () = cx.shipper.add_event(&row, (id.to_owned(), at)) => {}
            }
        }
    }
    true
}

async fn stopped(cx: &StreamContext, id: &str) -> bool {
    tokio::select! {
        () = cx.stop.cancelled() => false,
        inspected = cx.docker.inspect(id) => match inspected {
            Ok(inspected) => inspected.is_none_or(|inspected| inspected.state != State::Running),
            Err(_) => false,
        },
    }
}

fn start_point(inspected: &Details) -> OffsetDateTime {
    let mut from = OffsetDateTime::now_utc() - MAX_LOOKBACK;
    if let Some(started) = docker_time(&inspected.started_at) {
        let mut start = started - START_SLACK;
        if let Some(finished) = docker_time(&inspected.finished_at)
            && finished < started
            && finished > start
        {
            start = finished;
        }
        from = from.max(start);
    }
    from
}

/// Docker's zero time is none.
fn docker_time(raw: &str) -> Option<OffsetDateTime> {
    OffsetDateTime::parse(raw, &Rfc3339)
        .ok()
        .filter(|at| at.year() > 1)
}

fn failed(state: &mut StreamState, id: &str, source: Source, what: &str, err: &DockerError) {
    if err.not_found() {
        return;
    }
    state.retry_at = Some(Instant::now() + FOLLOW_RETRY);
    if !state.warned {
        tracing::warn!(
            container = short(id),
            table = %source.table(),
            error = report(err),
            retry_in = ?FOLLOW_RETRY,
            "collect logs: {what}"
        );
        state.warned = true;
    }
}
