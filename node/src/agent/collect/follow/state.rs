use std::collections::HashMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use futures_util::FutureExt as _;
use meridian_proto::agent::telemetry::{Ids, Table};
use meridian_proto::container::PROXY_LABEL;
use time::OffsetDateTime;
use tokio::task::JoinHandle;
use tokio::time::Instant;

use crate::agent::collect::positions::Positions;
use crate::agent::containers::label_ids;

#[derive(Debug, Clone, Copy)]
pub(super) enum Source {
    Logs(Ids),
    Http,
}

impl Source {
    pub(super) fn table(self) -> Table {
        match self {
            Self::Logs(_) => Table::Logs,
            Self::Http => Table::Http,
        }
    }

    pub(super) fn of(labels: &HashMap<String, String>) -> Option<Self> {
        if labels.contains_key(PROXY_LABEL) {
            return Some(Self::Http);
        }
        let ids = label_ids(labels);
        (!ids.service.is_nil()).then_some(Self::Logs(ids))
    }
}

#[derive(Debug, Default)]
pub(super) struct StreamState {
    pub(super) last: Option<OffsetDateTime>,
    pub(super) retry_at: Option<Instant>,
    pub(super) breaks: u32,
    pub(super) warned: bool,
    pub(super) drained: bool,
}

/// Lets lines that ship nothing still move the saved position.
#[derive(Debug, Default)]
struct Marks {
    queued: Option<OffsetDateTime>,
    passed: Option<OffsetDateTime>,
}

/// A mutex: the stream writes as it reads, the follower reads at each look; never held across an await.
#[derive(Debug, Clone, Default)]
pub(super) struct SharedMarks(Arc<Mutex<Marks>>);

impl SharedMarks {
    fn lock(&self) -> MutexGuard<'_, Marks> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(super) fn queue(&self, at: OffsetDateTime) {
        let mut marks = self.lock();
        marks.queued = marks.queued.max(Some(at));
    }

    pub(super) fn pass(&self, at: OffsetDateTime) {
        let mut marks = self.lock();
        marks.passed = marks.passed.max(Some(at));
    }
}

pub(super) enum Stream {
    Idle(StreamState),
    Running(JoinHandle<StreamState>),
}

pub(super) struct Followed {
    pub(super) source: Source,
    pub(super) marks: SharedMarks,
    pub(super) stream: Stream,
}

pub(super) fn settle(stream: &mut Stream) -> Option<&mut StreamState> {
    if let Stream::Running(task) = stream {
        if !task.is_finished() {
            return None;
        }
        // A task that panicked lost its state: start afresh.
        let state = task.now_or_never().and_then(Result::ok).unwrap_or_default();
        *stream = Stream::Idle(state);
    }
    match stream {
        Stream::Idle(state) => Some(state),
        Stream::Running(_) => None,
    }
}

/// Only once every row queued before them is taken, so a restart never reads them again.
pub(super) fn commit(positions: &Positions, id: &str, marks: &SharedMarks) {
    let (queued, passed) = {
        let marks = marks.lock();
        (marks.queued, marks.passed)
    };
    let Some(passed) = passed else {
        return;
    };
    let position = positions.get(id);
    if position.is_some_and(|position| passed <= position) {
        return;
    }
    if queued.is_some_and(|queued| position.is_none_or(|position| position < queued)) {
        return;
    }
    positions.advance(id, passed);
}
