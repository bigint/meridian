//! The node's control socket also carries the agent's live line. It runs in four parts, so
//! live traffic never holds up the desired state:
//! - the reader hands each message on, and drops a live frame the live part has no room for;
//! - the live part runs the [`AgentLine`], whose lookups may wait on Postgres;
//! - the writer sends what control queued before what the live line queued;
//! - control, here, pushes the desired state.
//!
//! Any part ending ends them all.

use std::time::Duration;

use axum::extract::ws::{Message, Utf8Bytes, WebSocket};
use bytes::Bytes;
use futures_util::stream::{SplitSink, SplitStream};
use futures_util::{SinkExt as _, StreamExt as _};
use meridian_proto::agent::line::AgentFrame;
use meridian_proto::node::control::{FromNode, PING_EVERY, SILENT_FOR};
use tokio::sync::mpsc;
use tokio::time::{Instant, MissedTickBehavior, timeout};
use tokio_util::sync::CancellationToken;

use super::control::{Control, LOOK_AGAIN, Push, RECHECK_TOKEN};
use crate::live::{AgentLine, socket};

const HAVES_WAITING: usize = 4;
const QUEUED: usize = 4;
/// Past this, live frames are dropped: a live page misses a beat rather than control waiting.
const FRAMES_WAITING: usize = 64;
const GOODBYE_TIMEOUT: Duration = Duration::from_secs(1);

pub(super) async fn run(mut control: Control, ws: WebSocket) {
    let (line, outgoing) = AgentLine::open(control.state.live.clone(), control.token.clone());
    let refuser = line.refuser();
    let line_closed = line.closed().clone();
    let done = CancellationToken::new();
    let (sink, stream) = ws.split();
    let (haves_tx, mut haves) = mpsc::channel(HAVES_WAITING);
    // One hello waiting is as good as more: it's the same machine.
    let (hellos_tx, hellos) = mpsc::channel(1);
    let (frames_tx, frames) = mpsc::channel(FRAMES_WAITING);
    let (queue, queued) = mpsc::channel(QUEUED);

    let heard = {
        let control = control.hearer();
        move || control.heard()
    };
    let inbound = Inbound {
        haves: haves_tx,
        hellos: hellos_tx,
        frames: frames_tx,
    };
    let reading = tokio::spawn(read(stream, inbound, heard, done.clone()));
    let living = tokio::spawn(live(line, hellos, frames, done.clone()));
    let writing = tokio::spawn(write(sink, queued, outgoing, line_closed, done.clone()));

    let start = Instant::now();
    let mut recheck = tokio::time::interval_at(start + RECHECK_TOKEN, RECHECK_TOKEN);
    let mut again = tokio::time::interval_at(start + LOOK_AGAIN, LOOK_AGAIN);
    again.set_missed_tick_behavior(MissedTickBehavior::Delay);
    let mut moved = control.state.world.watch();
    moved.mark_unchanged();
    loop {
        let push = tokio::select! {
            () = done.cancelled() => break,
            _ = recheck.tick() => {
                if !control.token_stands().await {
                    // The live line says so to the node and closes, which ends the rest.
                    refuser.refuse();
                }
                Push::Nothing
            }
            changed = moved.changed() => {
                if changed.is_err() {
                    break;
                }
                control.push().await
            }
            _ = again.tick() => control.push().await,
            Some(revision) = haves.recv() => control.have(revision).await,
        };
        match push {
            Push::Nothing => {}
            Push::Close => break,
            Push::Send(message) => {
                let Ok(text) = serde_json::to_string(&message) else {
                    continue;
                };
                let sent = tokio::select! {
                    () = done.cancelled() => false,
                    sent = queue.send(Utf8Bytes::from(text)) => sent.is_ok(),
                };
                if !sent {
                    break;
                }
            }
        }
    }
    done.cancel();
    let _ = tokio::join!(reading, living, writing);
}

struct Inbound {
    haves: mpsc::Sender<Option<String>>,
    hellos: mpsc::Sender<String>,
    frames: mpsc::Sender<AgentFrame>,
}

/// Ends once the node goes quiet past [`SILENT_FOR`], or the socket closes.
async fn read(
    mut stream: SplitStream<WebSocket>,
    inbound: Inbound,
    heard: impl Fn(),
    done: CancellationToken,
) {
    loop {
        let received = tokio::select! {
            () = done.cancelled() => break,
            received = timeout(SILENT_FOR, stream.next()) => received,
        };
        let Ok(received) = received else {
            break;
        };
        heard();
        let message = match received {
            Some(Ok(Message::Text(text))) => {
                serde_json::from_slice::<FromNode>(text.as_bytes()).ok()
            }
            Some(Ok(Message::Binary(bytes))) => serde_json::from_slice(&bytes).ok(),
            Some(Ok(Message::Close(_)) | Err(_)) | None => break,
            Some(Ok(_)) => None,
        };
        // A newer node may send what this Meridian doesn't know.
        let Some(message) = message else {
            continue;
        };
        match message {
            // Rare, and never dropped: control keeps up.
            FromNode::Have { revision } => {
                let sent = tokio::select! {
                    () = done.cancelled() => false,
                    sent = inbound.haves.send(revision) => sent.is_ok(),
                };
                if !sent {
                    break;
                }
            }
            FromNode::Hello { machine_id } => {
                let _ = inbound.hellos.try_send(machine_id);
            }
            FromNode::Stats(stats) => {
                let _ = inbound.frames.try_send(AgentFrame::Stats(stats));
            }
            FromNode::Logs(logs) => {
                let _ = inbound.frames.try_send(AgentFrame::Logs(logs));
            }
        }
    }
    done.cancel();
}

async fn live(
    mut line: AgentLine,
    mut hellos: mpsc::Receiver<String>,
    mut frames: mpsc::Receiver<AgentFrame>,
    done: CancellationToken,
) {
    loop {
        tokio::select! {
            () = done.cancelled() => break,
            Some(machine_id) = hellos.recv() => line.hello(&machine_id).await,
            Some(frame) = frames.recv() => line.frame(frame).await,
        }
    }
    line.close();
}

/// Control's messages go first; then the live line's, as long as it stays open.
async fn write(
    mut sink: SplitSink<WebSocket, Message>,
    mut queued: mpsc::Receiver<Utf8Bytes>,
    mut outgoing: mpsc::Receiver<Utf8Bytes>,
    line_closed: CancellationToken,
    done: CancellationToken,
) {
    let mut ping = tokio::time::interval_at(Instant::now() + PING_EVERY, PING_EVERY);
    loop {
        let message = tokio::select! {
            biased;
            () = done.cancelled() => break,
            Some(text) = queued.recv() => Message::Text(text),
            () = line_closed.cancelled() => {
                // Refused, or Meridian is going: say what's left, then hang up.
                socket::flush(&mut sink, &mut outgoing).await;
                break;
            }
            Some(text) = outgoing.recv() => Message::Text(text),
            _ = ping.tick() => Message::Ping(Bytes::new()),
        };
        if !socket::write(&mut sink, message).await {
            break;
        }
    }
    done.cancel();
    let _ = timeout(GOODBYE_TIMEOUT, sink.close()).await;
}
