//! Who is connected, and what they read: agent lines by server and by
//! token, browser streams by what they show, and the leases that tell agents
//! to stream while someone looks. The hub keeps one [`Registry`] behind a
//! mutex; nothing here awaits.

use std::borrow::Borrow;
use std::collections::HashMap;
use std::hash::Hash;
use std::time::Duration;
use uuid::Uuid;

use axum::extract::ws::Utf8Bytes;
use tokio::sync::mpsc;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

/// How long one watch or tail asks an agent to stream.
pub const LEASE: Duration = Duration::from_secs(30);
/// The least time between two lease messages for one server or container,
/// however many pages read it.
const RENEW_GAP: Duration = Duration::from_secs(5);
/// How many messages wait for a slow reader before more are dropped.
const SEND_BUFFER: usize = 256;

/// One connection, told apart from the others in the registry's sets.
pub type ConnId = u64;

/// One WebSocket's outbox. A message that can't wait is dropped: nothing
/// live is worth blocking the sender for.
#[derive(Clone, Debug)]
pub struct Outbox {
    tx: mpsc::Sender<Utf8Bytes>,
    closed: CancellationToken,
}

impl Outbox {
    /// An outbox that closes with `parent` (the hub's shutdown), and its
    /// receiving end for the connection's task.
    pub fn new(parent: &CancellationToken) -> (Self, mpsc::Receiver<Utf8Bytes>) {
        let (tx, rx) = mpsc::channel(SEND_BUFFER);
        let closed = parent.child_token();
        (Self { tx, closed }, rx)
    }

    /// Queues `message`, or drops it when the reader is behind or gone.
    pub fn send(&self, message: Utf8Bytes) {
        if !self.closed.is_cancelled() {
            // A full outbox drops the message: see the type's doc.
            let _ = self.tx.try_send(message);
        }
    }

    /// Hangs up: the connection's task flushes what is queued and ends.
    pub fn close(&self) {
        self.closed.cancel();
    }

    /// Cancelled once the connection should end.
    pub fn closed(&self) -> &CancellationToken {
        &self.closed
    }
}

/// Connections by key: the readers of one server's stats, say.
#[derive(Debug)]
pub struct Sets<K> {
    by_key: HashMap<K, HashMap<ConnId, Outbox>>,
}

impl<K> Default for Sets<K> {
    fn default() -> Self {
        Self {
            by_key: HashMap::new(),
        }
    }
}

impl<K: Eq + Hash> Sets<K> {
    pub fn add(&mut self, key: K, id: ConnId, outbox: &Outbox) {
        self.by_key
            .entry(key)
            .or_default()
            .insert(id, outbox.clone());
    }

    pub fn remove<Q>(&mut self, key: &Q, id: ConnId)
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        if let Some(set) = self.by_key.get_mut(key) {
            set.remove(&id);
            if set.is_empty() {
                self.by_key.remove(key);
            }
        }
    }

    /// Whether nobody is in any set.
    pub fn is_empty(&self) -> bool {
        self.by_key.is_empty()
    }

    /// Whether anyone is in `key`'s set.
    pub fn any<Q>(&self, key: &Q) -> bool
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        self.by_key.contains_key(key)
    }

    /// Queues `message` for everyone in `key`'s set.
    pub fn send<Q>(&self, key: &Q, message: &Utf8Bytes)
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        for outbox in self.members(key) {
            outbox.send(message.clone());
        }
    }

    /// Everyone in `key`'s set.
    pub fn members<Q>(&self, key: &Q) -> impl Iterator<Item = &Outbox>
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        self.by_key.get(key).into_iter().flat_map(HashMap::values)
    }
}

/// Whose a browser stream is, so signing out closes it.
#[derive(Clone, Debug)]
pub struct Reader {
    pub user: Uuid,
    pub session: Uuid,
    pub outbox: Outbox,
}

/// When each lease ends, and when each was last sent.
#[derive(Debug, Default)]
pub struct Leases {
    /// Server id: when its stats lease ends.
    stats: HashMap<Uuid, Instant>,
    stats_sent: HashMap<Uuid, Instant>,
    /// Placement id: when its tail ends.
    tails: HashMap<Uuid, Instant>,
    tails_sent: HashMap<Uuid, Instant>,
    /// Traffic subject: when the last page reading it stops.
    traffic: HashMap<String, Instant>,
    /// Server id: when the traffic pages stop reading its proxy.
    traffic_servers: HashMap<Uuid, Instant>,
}

impl Leases {
    /// Starts or renews a server's stats lease, unless one went out less
    /// than [`RENEW_GAP`] ago. Says whether to send the watch.
    pub fn watch(&mut self, server: Uuid, now: Instant) -> bool {
        if self
            .stats_sent
            .get(&server)
            .is_some_and(|sent| now - *sent < RENEW_GAP)
        {
            return false;
        }
        self.stats_sent.insert(server, now);
        self.stats.insert(server, now + LEASE);
        true
    }

    /// Starts or renews a placement's tail. A new reader (`backlog > 0`)
    /// always gets through; renewals at most once per [`RENEW_GAP`]. Says
    /// whether to send the tail.
    pub fn tail(&mut self, placement: Uuid, backlog: u32, now: Instant) -> bool {
        if backlog == 0
            && self
                .tails_sent
                .get(&placement)
                .is_some_and(|sent| now - *sent < RENEW_GAP)
        {
            return false;
        }
        self.tails_sent.insert(placement, now);
        self.tails.insert(placement, now + LEASE);
        true
    }

    /// Marks a traffic subject, and the servers of its proxies, as read.
    pub fn watch_traffic(
        &mut self,
        subject: &str,
        servers: impl Iterator<Item = Uuid>,
        now: Instant,
    ) {
        let until = now + LEASE;
        self.traffic.insert(subject.to_owned(), until);
        for server in servers {
            self.traffic_servers.insert(server, until);
        }
    }

    /// Whether a page reads `subject`'s traffic, and the traffic of
    /// `server`'s proxy.
    pub fn traffic_read(&self, subject: &str, server: Uuid, now: Instant) -> bool {
        self.traffic.get(subject).is_some_and(|until| now < *until)
            && self
                .traffic_servers
                .get(&server)
                .is_some_and(|until| now < *until)
    }

    /// What is left of a server's stats lease.
    pub fn stats_left(&self, server: Uuid, now: Instant) -> Option<Duration> {
        left(self.stats.get(&server), now)
    }

    /// What is left of a placement's tail.
    pub fn tail_left(&self, placement: Uuid, now: Instant) -> Option<Duration> {
        left(self.tails.get(&placement), now)
    }

    /// Forgets what has lapsed, so the maps don't grow with every server
    /// and container ever read.
    pub fn sweep(&mut self, now: Instant) {
        let current = |until: &mut Instant| *until > now;
        let recent = |sent: &mut Instant| now - *sent <= LEASE;
        self.stats.retain(|_, t| current(t));
        self.tails.retain(|_, t| current(t));
        self.traffic.retain(|_, t| current(t));
        self.traffic_servers.retain(|_, t| current(t));
        self.stats_sent.retain(|_, t| recent(t));
        self.tails_sent.retain(|_, t| recent(t));
    }
}

fn left(until: Option<&Instant>, now: Instant) -> Option<Duration> {
    until
        .map(|until| until.saturating_duration_since(now))
        .filter(|left| !left.is_zero())
}

/// A lease's length in whole seconds, rounded up, as the agent reads it.
pub fn whole_seconds(left: Duration) -> u32 {
    let seconds = left.as_secs() + u64::from(left.subsec_nanos() > 0);
    u32::try_from(seconds).unwrap_or(u32::MAX)
}

/// Everything the hub tracks.
#[derive(Debug, Default)]
pub struct Registry {
    /// Agent lines whose hello was taken, by server id.
    pub agents: Sets<Uuid>,
    /// Every agent line, by the id of the token it authenticated with.
    pub tokens: Sets<Uuid>,
    /// Stats readers by server id.
    pub stats: Sets<Uuid>,
    /// Log readers by placement id.
    pub logs: Sets<Uuid>,
    /// Traffic readers by subject.
    pub traffic: Sets<String>,
    /// Build log readers by deployment id.
    pub builds: Sets<Uuid>,
    /// Every browser stream.
    pub readers: HashMap<ConnId, Reader>,
    pub leases: Leases,
}
