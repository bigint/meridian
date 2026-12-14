// Package hub carries live data: topic signals between replicas, agents' live lines, and the
// pages that read them. Everything is in memory; a slow reader loses messages rather than holding
// anyone up.
package hub

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/google/uuid"
)

// RenewEvery must match `RENEW_EVERY` in `web/lib/live.ts`.
const RenewEvery = 10 * time.Second

// How long a page may stay open after its session ends, should the signal saying so be lost.
const sessionsEvery = 60 * time.Second

// Silence ends a page's line: a hidden tab's timers slow down, but not this much.
const Silence = 75 * time.Second

// After the first topic moves, so the rest of a burst goes in the same signal.
const gather = 50 * time.Millisecond

// Between signals, so a busy fleet sends a few a second, not one per move.
const minGap = 500 * time.Millisecond

// MaxPlacements is how many placements one page reads; its grant holds no more.
const MaxPlacements = 20

const sweepEvery = time.Minute

// Placement is a container a page reads, where it runs.
type Placement struct {
	ID          uuid.UUID
	ServerID    uuid.UUID
	ContainerID string
}

// Hub holds every live line this replica serves.
type Hub struct {
	store   *store.Store
	replica replica
	// kick wakes the Cloudflare pass, if this replica leads.
	kick chan struct{}
	// kicked is a kick asked for since the last signal.
	kicked atomic.Bool
	// wake is rung when a topic moves or a kick is asked for.
	wake chan struct{}
	said *queue[string]
	asks *queue[ask]
	// The queues are drained once, by the goroutines Spawn starts.
	queuesTaken atomic.Bool

	// Topics that moved since the last signal: for every replica, and for this one's alone.
	pendingMu sync.Mutex
	pending   map[Topic]struct{}
	localMu   sync.Mutex
	local     map[Topic]struct{}

	// mu guards registry; nothing waits while holding it.
	mu       sync.Mutex
	registry registry

	// shutdown ends when Run returns, closing every line.
	shutdown context.Context
	cancel   context.CancelFunc
	lastID   atomic.Uint64
}

// queue is a queue that never makes its sender wait.
type queue[T any] struct {
	mu    sync.Mutex
	items []T
	ready chan struct{}
}

func newQueue[T any]() *queue[T] {
	return &queue[T]{ready: make(chan struct{}, 1)}
}

func (q *queue[T]) push(item T) {
	q.mu.Lock()
	q.items = append(q.items, item)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// take is everything queued, oldest first.
func (q *queue[T]) take() []T {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := q.items
	q.items = nil
	return items
}

// New makes the hub; kick is rung when the leader's Cloudflare pass should run.
func New(st *store.Store, cfg *config.Config, kick chan struct{}) *Hub {
	shutdown, cancel := context.WithCancel(context.Background())
	return &Hub{
		store:    st,
		replica:  newReplica(cfg),
		kick:     kick,
		wake:     make(chan struct{}, 1),
		said:     newQueue[string](),
		asks:     newQueue[ask](),
		pending:  map[Topic]struct{}{},
		local:    map[Topic]struct{}{},
		registry: newRegistry(),
		shutdown: shutdown,
		cancel:   cancel,
	}
}

func (h *Hub) Store() *store.Store {
	return h.store
}

// Replica is this replica's id.
func (h *Hub) Replica() uuid.UUID {
	return h.replica.ID
}

// PeerBearer is what this replica shows another to be one.
func (h *Hub) PeerBearer() string {
	return "Bearer " + h.replica.Key
}

// IsPeer is whether the request comes from another replica.
func (h *Hub) IsPeer(headers http.Header) bool {
	return isPeer(h.replica, headers)
}

func (h *Hub) wakeUp() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// KickCloudflare runs the leader's Cloudflare pass, within minGap.
func (h *Hub) KickCloudflare() {
	h.kicked.Store(true)
	h.wakeUp()
}

// Changed refreshes the pages showing the topics, and Cloudflare looks again.
func (h *Hub) Changed(topics []Topic) {
	h.Publish(topics)
	h.KickCloudflare()
}

// Publish tells every replica's browsers, within minGap.
func (h *Hub) Publish(topics []Topic) {
	h.pendingMu.Lock()
	for _, topic := range topics {
		h.pending[topic] = struct{}{}
	}
	h.pendingMu.Unlock()
	h.wakeUp()
}

// PublishHere tells this replica's browsers within minGap: the feed's changes, which every
// replica takes itself.
func (h *Hub) PublishHere(topics []Topic) {
	h.localMu.Lock()
	for _, topic := range topics {
		h.local[topic] = struct{}{}
	}
	h.localMu.Unlock()
	h.wakeUp()
}

// Sorted is the topics in their order.
func Sorted(set map[Topic]struct{}) []Topic {
	topics := make([]Topic, 0, len(set))
	for topic := range set {
		topics = append(topics, topic)
	}
	slices.SortFunc(topics, compareTopics)
	return topics
}

// announce says what moved since the last signal, to every replica and to this one's pages.
func (h *Hub) announce() {
	h.pendingMu.Lock()
	pending := h.pending
	h.pending = map[Topic]struct{}{}
	h.pendingMu.Unlock()
	h.sayTopics(Sorted(pending))
	if h.kicked.Swap(false) {
		h.say(signal{Kick: true})
	}
	h.localMu.Lock()
	here := h.local
	h.local = map[Topic]struct{}{}
	h.localMu.Unlock()
	h.fanOut(Sorted(here))
}

func (h *Hub) fanOut(topics []Topic) {
	h.mu.Lock()
	defer h.mu.Unlock()
	lines := map[ConnID]Outbox{}
	for _, topic := range topics {
		for id, outbox := range h.registry.topics.lines(topic) {
			lines[id] = outbox
		}
	}
	refresh(lines)
}

// RefreshAll refreshes every page this replica serves, for when what moved isn't known.
func (h *Hub) RefreshAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	lines := map[ConnID]Outbox{}
	for _, set := range h.registry.topics.byKey {
		for id, outbox := range set {
			lines[id] = outbox
		}
	}
	refresh(lines)
}

// DisconnectToken works on every replica: the token's line may be on any.
func (h *Hub) DisconnectToken(tokenID uuid.UUID) {
	h.refuseToken(tokenID)
	h.say(signal{Token: &tokenSignal{From: h.Replica(), Token: tokenID}})
}

// EndSession closes the session's pages on every replica.
func (h *Hub) EndSession(sessionID uuid.UUID) {
	h.closeReaders(func(session uuid.UUID) bool { return session == sessionID })
	h.say(signal{EndSession: &sessionSignal{From: h.Replica(), Session: sessionID}})
}

// BuildLog reaches the build's readers, who may be on any replica.
func (h *Hub) BuildLog(deploymentID uuid.UUID, text string) {
	h.buildLogHere(deploymentID, text)
	h.sayBuild(deploymentID, text)
}

func (h *Hub) refuseToken(tokenID uuid.UUID) {
	h.mu.Lock()
	lines := h.registry.tokens.members(tokenID)
	h.mu.Unlock()
	for _, outbox := range lines {
		refuse(outbox)
	}
}

func (h *Hub) buildLogHere(deploymentID uuid.UUID, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.registry.builds.has(deploymentID) {
		h.registry.builds.send(deploymentID, pageMessage("build", text))
	}
}

// Run signals as soon as something moves, then rests minGap; a move meanwhile goes next. It
// hangs up every line at the end, since HTTP's drain doesn't close upgraded connections.
func (h *Hub) Run(ctx context.Context) {
	defer h.cancel()
	sweep := time.NewTicker(sweepEvery)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
			if !Sleep(ctx, gather) {
				return
			}
			h.announce()
			if !Sleep(ctx, minGap) {
				return
			}
		case <-sweep.C:
			h.mu.Lock()
			h.registry.leases.sweep(time.Now())
			h.mu.Unlock()
		}
	}
}

// Sleep waits d; false if ctx ends first.
func Sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// watch asks the agent for stats. Its line may be on another replica: then that one is asked.
func (h *Hub) watch(server uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.registry.leases.watch(server, time.Now()) {
		return
	}
	if h.registry.agents.has(server) {
		h.registry.agents.send(server, agentMessage(watchMessage(lease)))
		return
	}
	h.ask(ask{Watch: &watchAsk{Server: server}})
}

// tail asks the agent for the placement's logs, or its requests when traffic is set; through
// another replica if that one holds the agent's line.
func (h *Hub) tail(placement Placement, backlog uint32, traffic bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.registry.leases.tail(placement.ID, backlog, time.Now()) {
		return
	}
	if h.registry.agents.has(placement.ServerID) {
		message := tailMessage(placement.ContainerID, lease, backlog)
		h.registry.agents.send(placement.ServerID, agentMessage(message))
		return
	}
	h.ask(ask{Tail: &tailAsk{
		Placement: placement.ID,
		Server:    placement.ServerID,
		Container: placement.ContainerID,
		Backlog:   backlog,
		Traffic:   traffic,
	}})
}

// watchHere is for a peer: it never asks on.
func (h *Hub) watchHere(server uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.registry.leases.watch(server, time.Now()) {
		h.registry.agents.send(server, agentMessage(watchMessage(lease)))
	}
}

func (h *Hub) tailHere(placement Placement, backlog uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.registry.leases.tail(placement.ID, backlog, time.Now()) {
		message := tailMessage(placement.ContainerID, lease, backlog)
		h.registry.agents.send(placement.ServerID, agentMessage(message))
	}
}

func (h *Hub) watchTraffic(proxies []Placement) {
	servers := make([]uuid.UUID, 0, len(proxies))
	for _, proxy := range proxies {
		servers = append(servers, proxy.ServerID)
	}
	h.mu.Lock()
	h.registry.leases.watchTraffic(servers, time.Now())
	h.mu.Unlock()
}

// checkSessions closes the pages whose session has ended, should the signal saying so have been
// lost.
func (h *Hub) checkSessions(ctx context.Context) {
	every := time.NewTicker(sessionsEvery)
	defer every.Stop()
	for {
		h.closeEndedSessions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

func (h *Hub) closeEndedSessions(ctx context.Context) {
	open := h.openSessions()
	if len(open) == 0 {
		return
	}
	live, err := h.liveSessions(ctx, open)
	if err != nil {
		slog.Warn("live: check the sessions of open pages", "error", err.Error())
		return
	}
	h.closeReaders(func(session uuid.UUID) bool {
		_, ok := live[session]
		return !ok
	})
}

func (h *Hub) openSessions() []uuid.UUID {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[uuid.UUID]struct{}{}
	open := []uuid.UUID{}
	for _, reader := range h.registry.readers {
		if _, ok := seen[reader.session]; ok {
			continue
		}
		seen[reader.session] = struct{}{}
		open = append(open, reader.session)
	}
	return open
}

func (h *Hub) liveSessions(ctx context.Context, open []uuid.UUID) (map[uuid.UUID]struct{}, error) {
	rows, err := h.store.Read().Query(ctx, "SELECT id FROM sessions WHERE id = ANY($1)", open)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	live := map[uuid.UUID]struct{}{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		live[id] = struct{}{}
	}
	return live, rows.Err()
}

func (h *Hub) closeReaders(matches func(uuid.UUID) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, reader := range h.registry.readers {
		if matches(reader.session) {
			reader.outbox.Close()
		}
	}
}

func (h *Hub) nextID() ConnID {
	return h.lastID.Add(1)
}

func refresh(lines map[ConnID]Outbox) {
	message := pageMessage("refresh", true)
	for _, outbox := range lines {
		outbox.Send(message)
	}
}

// refuse tells the agent its token was revoked; the writer flushes what's queued before it
// hangs up.
func refuse(outbox Outbox) {
	outbox.Send(agentMessage(proto.ToNode{Type: proto.ToNodeRefused}))
	outbox.Close()
}

func watchMessage(left time.Duration) proto.ToNode {
	return proto.ToNode{Type: proto.ToNodeWatch, Seconds: wholeSeconds(left)}
}

func tailMessage(container string, left time.Duration, backlog uint32) proto.ToNode {
	return proto.ToNode{
		Type:      proto.ToNodeTail,
		Container: container,
		Seconds:   wholeSeconds(left),
		Backlog:   backlog,
	}
}

// Routes is the route other replicas reach this one by.
func (h *Hub) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET " + PeerPath, Handler: h.handlePeer},
	}
}

// Spawn starts the hub's goroutines in the tasks' "live" group.
func Spawn(hub *Hub, t *tasks.Tasks) {
	group := t.Group("live")
	ctx := group.Context()
	group.Go(func() { hub.Run(ctx) })
	group.Go(func() { hub.listen(ctx) })
	group.Go(func() { hub.checkSessions(ctx) })
	if hub.queuesTaken.Swap(true) {
		return
	}
	group.Go(func() { hub.sendSignals(ctx) })
	group.Go(func() { hub.askPeers(ctx) })
}
