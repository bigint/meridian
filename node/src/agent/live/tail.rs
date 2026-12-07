use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use meridian_proto::agent::line::{AgentFrame, LogBatch, LogReply, LogsFrame};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::sync::{mpsc, watch};
use tokio::time::{MissedTickBehavior, timeout};
use tokio_util::sync::CancellationToken;

use super::batcher::{BATCH_EVERY, Batcher};
use super::outbox::Outbox;
use crate::agent::containers::{classify, short};
use crate::agent::docker::{Docker, DockerError, Inspected, Line, LogError, LogReader, LogsFrom};

/// A socket proxy cuts streams idle for 10 minutes; reopen after this pause.
const REOPEN_AFTER: Duration = Duration::from_secs(1);
/// As far as one slow write can back Docker's stream up.
const LINES_AHEAD: usize = 64;
const BACKLOG_TIMEOUT: Duration = Duration::from_secs(15);

const REFUSED_NOT_FOUND: &str = "container not found";
const REFUSED_NOT_OURS: &str = "not a Meridian container";
const REFUSED_DOCKER: &str = "cannot read the container's logs";

#[derive(Debug, Clone)]
pub struct TailContext {
    pub docker: Docker,
    pub outbox: Outbox,
    pub id: String,
    pub stop: CancellationToken,
}

impl TailContext {
    async fn send(&self, batch: LogBatch) {
        self.outbox
            .send(&AgentFrame::Logs(LogsFrame::Batch(batch)))
            .await;
    }

    async fn sleep(&self, wait: Duration) -> bool {
        tokio::select! {
            () = self.stop.cancelled() => false,
            () = tokio::time::sleep(wait) => true,
        }
    }
}

pub async fn refuse(outbox: &Outbox, container: &str, why: &str) {
    let reply = LogReply {
        container: container.to_owned(),
        refused: Some(why.to_owned()),
    };
    outbox
        .send(&AgentFrame::Logs(LogsFrame::Reply(reply)))
        .await;
}

pub async fn follow(cx: TailContext, backlog: u32, admitted: watch::Sender<bool>) {
    let admission = tokio::select! {
        () = cx.stop.cancelled() => return,
        admission = admit(&cx) => admission,
    };
    let inspected = match admission {
        Ok(inspected) => inspected,
        Err(why) => {
            refuse(&cx.outbox, &cx.id, why).await;
            return;
        }
    };
    admitted.send_replace(true);
    if inspected.status != "running" && backlog == 0 {
        // Nothing to replay and nothing new to come; a later lease follows it once it runs again.
        return;
    }

    // Docker stamps lines with this host's clock.
    let since = OffsetDateTime::now_utc();
    tracing::debug!(
        container = short(&cx.id),
        backlog,
        "following container logs"
    );
    let mut reader = cx.docker.logs(&cx.id, true, LogsFrom::Tail(backlog));
    let mut batcher = Batcher::new(&cx.id);
    let mut from = since;
    let mut reopened = false;
    loop {
        match pump(&cx, reader, since, backlog > 0, &mut batcher).await {
            Pumped::Stopped => return,
            Pumped::Unopened(err) if !reopened => {
                let why = if matches!(err, DockerError::NotFound) {
                    REFUSED_NOT_FOUND
                } else {
                    tracing::warn!(
                        container = short(&cx.id),
                        error = report(&err),
                        "container logs: cannot open the stream"
                    );
                    REFUSED_DOCKER
                };
                refuse(&cx.outbox, &cx.id, why).await;
                return;
            }
            Pumped::Unopened(err) => {
                tracing::warn!(
                    container = short(&cx.id),
                    error = report(&err),
                    "container logs: cannot reopen the stream"
                );
                finish(&cx, &mut batcher).await;
                return;
            }
            Pumped::Ended { last, broke } => {
                if let Some(err) = broke {
                    tracing::warn!(
                        container = short(&cx.id),
                        error = report(&err),
                        "container logs: the stream broke"
                    );
                }
                from = from.max(last.unwrap_or(from));
            }
        }
        if !still_running(&cx).await {
            finish(&cx, &mut batcher).await;
            return;
        }
        // A pause, so a stream that keeps closing can't spin.
        if !cx.sleep(REOPEN_AFTER).await {
            return;
        }
        reader = cx.docker.logs(&cx.id, true, LogsFrom::After(from));
        reopened = true;
    }
}

async fn finish(cx: &TailContext, batcher: &mut Batcher) {
    if let Some(batch) = batcher.finish() {
        cx.send(batch).await;
    }
}

/// Meridian's say-so never replaces this check: never the agent's own container.
async fn admit(cx: &TailContext) -> Result<Inspected, &'static str> {
    let inspected = match cx.docker.inspect(&cx.id).await {
        Ok(inspected) => inspected,
        Err(DockerError::NotFound) => return Err(REFUSED_NOT_FOUND),
        Err(err) => {
            tracing::warn!(
                container = short(&cx.id),
                error = report(&err),
                "container logs: cannot inspect the container"
            );
            return Err(REFUSED_DOCKER);
        }
    };
    // An id that is really a name or a prefix.
    if inspected.id != cx.id {
        return Err(REFUSED_NOT_FOUND);
    }
    if classify(&inspected.labels).is_none() {
        return Err(REFUSED_NOT_OURS);
    }
    Ok(inspected)
}

async fn still_running(cx: &TailContext) -> bool {
    tokio::select! {
        () = cx.stop.cancelled() => false,
        inspected = cx.docker.inspect(&cx.id) => {
            inspected.is_ok_and(|c| c.id == cx.id && c.status == "running")
        }
    }
}

enum Pumped {
    Stopped,
    Unopened(DockerError),
    Ended {
        last: Option<OffsetDateTime>,
        broke: Option<DockerError>,
    },
}

/// Reads in one task and batches in this one, so a slow write to Meridian never stops the reader.
async fn pump(
    cx: &TailContext,
    mut reader: LogReader,
    since: OffsetDateTime,
    has_backlog: bool,
    batcher: &mut Batcher,
) -> Pumped {
    let (lines, mut ahead) = mpsc::channel::<Line>(LINES_AHEAD);
    let stop = cx.stop.clone();
    let reading = tokio::spawn(async move {
        loop {
            let next = tokio::select! {
                () = stop.cancelled() => return Ok(()),
                next = reader.next() => next,
            };
            match next {
                None => return Ok(()),
                Some(Err(err)) => return Err(err),
                Some(Ok(line)) => {
                    if lines.send(line).await.is_err() {
                        return Ok(());
                    }
                }
            }
        }
    });
    // Every early return below is the tail being stopped, which stops the reader too.
    let mut last: Option<OffsetDateTime> = None;
    let mut ticker = tokio::time::interval(BATCH_EVERY / 5);
    ticker.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = cx.stop.cancelled() => return Pumped::Stopped,
            line = ahead.recv() => {
                let Some(line) = line else { break };
                if let Some(at) = line.at {
                    last = Some(last.map_or(at, |last| last.max(at)));
                }
                let history = has_backlog && line.at.is_some_and(|at| at <= since);
                if batcher.held() {
                    // Drop a live line: waiting would leave the reader further behind Docker.
                    if !history {
                        batcher.skip();
                        continue;
                    }
                    if !wait_turn(cx, batcher).await {
                        return Pumped::Stopped;
                    }
                }
                if let Some(batch) = batcher.add(line, history) {
                    cx.send(batch).await;
                }
            }
            _ = ticker.tick() => {
                if let Some(batch) = batcher.flush_due() {
                    cx.send(batch).await;
                }
            }
        }
    }
    let ended = reading.await;
    if cx.stop.is_cancelled() {
        return Pumped::Stopped;
    }
    match ended {
        Ok(Err(LogError::Open(err))) => Pumped::Unopened(err),
        Ok(Err(LogError::Broke(err))) => Pumped::Ended {
            last,
            broke: Some(err),
        },
        Ok(Ok(())) | Err(_) => Pumped::Ended { last, broke: None },
    }
}

async fn wait_turn(cx: &TailContext, batcher: &mut Batcher) -> bool {
    while batcher.held() {
        if !cx.sleep(batcher.wait()).await {
            return false;
        }
    }
    if let Some(batch) = batcher.flush_due() {
        cx.send(batch).await;
    }
    true
}

pub async fn fetch_backlog(
    cx: TailContext,
    n: u32,
    mut admitted: watch::Receiver<bool>,
    fetching: Arc<AtomicBool>,
) {
    tokio::select! {
        () = cx.stop.cancelled() => {}
        // The guard `wait_for` returns can't be held across an await.
        accepted = async { admitted.wait_for(|admitted| *admitted).await.is_ok() } => {
            if accepted {
                let _ = timeout(BACKLOG_TIMEOUT, read_backlog(&cx, n)).await;
            }
        }
    }
    fetching.store(false, Ordering::Release);
}

async fn read_backlog(cx: &TailContext, n: u32) {
    let mut reader = cx.docker.logs(&cx.id, false, LogsFrom::Tail(n));
    let mut batcher = Batcher::new(&cx.id);
    loop {
        let next = tokio::select! {
            () = cx.stop.cancelled() => return,
            next = reader.next() => next,
        };
        let line = match next {
            Some(Ok(line)) => line,
            Some(Err(LogError::Open(err))) => {
                tracing::warn!(
                    container = short(&cx.id),
                    error = report(&err),
                    "container logs: cannot fetch the backlog"
                );
                return;
            }
            Some(Err(LogError::Broke(_))) | None => break,
        };
        while batcher.held() {
            if !cx.sleep(batcher.wait()).await {
                return;
            }
        }
        if let Some(batch) = batcher.add(line, true) {
            cx.send(batch).await;
        }
    }
    if let Some(batch) = batcher.flush(false) {
        cx.send(batch).await;
    }
}
