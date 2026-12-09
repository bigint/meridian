use std::borrow::Borrow;
use std::collections::HashMap;
use std::hash::Hash;
use std::sync::Arc;
use std::time::Duration;
use uuid::Uuid;

use axum::extract::ws::Utf8Bytes;
use tokio::sync::mpsc;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use super::topics::Topic;

pub const LEASE: Duration = Duration::from_secs(30);
const RENEW_GAP: Duration = Duration::from_secs(5);
const SEND_BUFFER: usize = 256;

pub type ConnId = u64;

/// A message that can't wait is dropped: nothing live is worth blocking the sender for.
#[derive(Clone, Debug)]
pub struct Outbox {
    tx: mpsc::Sender<Utf8Bytes>,
    closed: CancellationToken,
    /// A first line put before each message: a peer's link tells by it what the message is for.
    tag: Option<Arc<str>>,
}

impl Outbox {
    pub fn new(parent: &CancellationToken) -> (Self, mpsc::Receiver<Utf8Bytes>) {
        let (tx, rx) = mpsc::channel(SEND_BUFFER);
        let closed = parent.child_token();
        (
            Self {
                tx,
                closed,
                tag: None,
            },
            rx,
        )
    }

    pub fn tagged(&self, tag: &str) -> Self {
        Self {
            tag: Some(tag.into()),
            ..self.clone()
        }
    }

    pub fn send(&self, message: Utf8Bytes) {
        if self.closed.is_cancelled() {
            return;
        }
        let message = match &self.tag {
            Some(tag) => Utf8Bytes::from(format!("{tag}\n{}", message.as_str())),
            None => message,
        };
        let _ = self.tx.try_send(message);
    }

    pub fn close(&self) {
        self.closed.cancel();
    }

    /// Another replica's link, which passes what it gets on to that replica's browsers.
    fn is_peer(&self) -> bool {
        self.tag.is_some()
    }

    pub fn closed(&self) -> &CancellationToken {
        &self.closed
    }
}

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

    pub fn is_empty(&self) -> bool {
        self.by_key.is_empty()
    }

    pub fn any<Q>(&self, key: &Q) -> bool
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        self.by_key.contains_key(key)
    }

    pub fn send<Q>(&self, key: &Q, message: &Utf8Bytes)
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        for outbox in self.members(key) {
            outbox.send(message.clone());
        }
    }

    /// A frame another replica relayed goes to this replica's browsers only: sent on to a peer, it
    /// would come back, and go round for as long as anyone watched.
    pub fn send_relayed<Q>(&self, key: &Q, message: &Utf8Bytes)
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        for outbox in self.members(key).filter(|outbox| !outbox.is_peer()) {
            outbox.send(message.clone());
        }
    }

    /// Each line of the key once, with its id.
    pub fn lines<Q>(&self, key: &Q) -> impl Iterator<Item = (&ConnId, &Outbox)>
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        self.by_key.get(key).into_iter().flatten()
    }

    pub fn all(&self) -> impl Iterator<Item = (&ConnId, &Outbox)> {
        self.by_key.values().flatten()
    }

    pub fn members<Q>(&self, key: &Q) -> impl Iterator<Item = &Outbox>
    where
        K: Borrow<Q>,
        Q: Eq + Hash + ?Sized,
    {
        self.by_key.get(key).into_iter().flat_map(HashMap::values)
    }
}

#[derive(Clone, Debug)]
pub struct Reader {
    pub session: Uuid,
    pub outbox: Outbox,
}

#[derive(Debug, Default)]
pub struct Leases {
    stats: HashMap<Uuid, Instant>,
    stats_sent: HashMap<Uuid, Instant>,
    tails: HashMap<Uuid, Instant>,
    tails_sent: HashMap<Uuid, Instant>,
    traffic: HashMap<String, Instant>,
    traffic_servers: HashMap<Uuid, Instant>,
}

impl Leases {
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

    /// A new reader always gets through; renewals at most once per [`RENEW_GAP`].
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

    pub fn traffic_read(&self, subject: &str, server: Uuid, now: Instant) -> bool {
        self.traffic.get(subject).is_some_and(|until| now < *until)
            && self
                .traffic_servers
                .get(&server)
                .is_some_and(|until| now < *until)
    }

    pub fn stats_left(&self, server: Uuid, now: Instant) -> Option<Duration> {
        left(self.stats.get(&server), now)
    }

    pub fn tail_left(&self, placement: Uuid, now: Instant) -> Option<Duration> {
        left(self.tails.get(&placement), now)
    }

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

pub fn whole_seconds(left: Duration) -> u32 {
    let seconds = left.as_secs() + u64::from(left.subsec_nanos() > 0);
    u32::try_from(seconds).unwrap_or(u32::MAX)
}

#[derive(Debug, Default)]
pub struct Registry {
    pub agents: Sets<Uuid>,
    pub tokens: Sets<Uuid>,
    pub stats: Sets<Uuid>,
    pub logs: Sets<Uuid>,
    pub traffic: Sets<String>,
    pub builds: Sets<Uuid>,
    pub topics: Sets<Topic>,
    pub readers: HashMap<ConnId, Reader>,
    pub leases: Leases,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_frame_relayed_from_a_peer_reaches_this_replicas_browsers_but_no_peer() {
        let shutdown = CancellationToken::new();
        let (browser, mut to_browser) = Outbox::new(&shutdown);
        let (peer, mut to_peer) = Outbox::new(&shutdown);
        let mut sets: Sets<&str> = Sets::default();
        sets.add("fleet", 1, &browser);
        sets.add("fleet", 2, &peer.tagged("traffic fleet"));

        sets.send_relayed("fleet", &Utf8Bytes::from("frame"));

        assert_eq!(to_browser.try_recv().unwrap().as_str(), "frame");
        assert!(to_peer.try_recv().is_err());
    }

    #[test]
    fn a_frame_from_this_replicas_own_agent_reaches_browsers_and_peers() {
        let shutdown = CancellationToken::new();
        let (browser, mut to_browser) = Outbox::new(&shutdown);
        let (peer, mut to_peer) = Outbox::new(&shutdown);
        let mut sets: Sets<&str> = Sets::default();
        sets.add("fleet", 1, &browser);
        sets.add("fleet", 2, &peer.tagged("traffic fleet"));

        sets.send("fleet", &Utf8Bytes::from("frame"));

        assert_eq!(to_browser.try_recv().unwrap().as_str(), "frame");
        assert_eq!(to_peer.try_recv().unwrap().as_str(), "traffic fleet\nframe");
    }
}
