// Package live is Meridian's own hub for what is never stored: live stats,
// container logs and traffic. Agents hold one WebSocket each on /cable,
// speaking Action Cable's JSON protocol as the agents in the field already
// do; browsers read on /live. Leases tell an agent to stream only while
// someone is looking. Everything is in memory: one Meridian process, and
// state that is gone on restart is state nobody needed.
package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/store"
)

const (
	// Lease is how long one watch or tail asks an agent to stream.
	Lease = 30 * time.Second
	// renewGap is the least time between two lease messages for one server
	// or container, however many pages read.
	renewGap = 5 * time.Second
	// RenewEvery is how often a page says it is still open, and Silence how
	// long a quiet page keeps its leases (a hidden tab's timers slow down).
	RenewEvery = 10 * time.Second
	Silence    = 75 * time.Second
	// sendBuffer is how many messages wait for a slow reader before more are dropped.
	sendBuffer = 256
	// Fleet is the Traffic page's subject: every app.
	Fleet = "fleet"
)

// conn is one WebSocket's outbox. Messages that can't wait are dropped:
// nothing live is worth blocking for.
type conn struct {
	out    chan []byte
	closed chan struct{}
	once   sync.Once
}

func newConn() *conn { return &conn{out: make(chan []byte, sendBuffer), closed: make(chan struct{})} }

func (c *conn) send(msg []byte) {
	select {
	case <-c.closed:
	case c.out <- msg:
	default:
	}
}

func (c *conn) close() { c.once.Do(func() { close(c.closed) }) }

// Hub routes frames from agents to the browsers reading them, and leases
// from browsers to agents.
type Hub struct {
	Store  *store.Store
	Grants *Grants
	Log    *slog.Logger
	Now    func() time.Time

	mu      sync.Mutex
	agents  map[int64]map[*agentConn]struct{} // by server id
	byToken map[int64]map[*agentConn]struct{} // by token id
	stats   map[int64]map[*conn]struct{}      // readers by server id
	logs    map[int64]map[*conn]struct{}      // readers by placement id
	traffic map[string]map[*conn]struct{}     // readers by "fleet" or app id
	pages   map[int64]map[*conn]struct{}      // pages that refresh, all under 0
	builds  map[int64]map[*conn]struct{}      // readers of a build log, by deployment id
	readers map[*conn]reader                  // every browser stream, by whose session it is
	dirty   bool                              // something changed since the last refresh

	statsLease    map[int64]time.Time // server id: when the lease ends
	statsSent     map[int64]time.Time // server id: when a watch last went out
	tailLease     map[int64]time.Time // placement id
	tailSent      map[int64]time.Time // placement id
	trafficWatch  map[string]time.Time
	trafficServer map[int64]time.Time
}

// NewHub makes an empty hub.
func NewHub(st *store.Store, grants *Grants, log *slog.Logger, now func() time.Time) *Hub {
	return &Hub{
		Store: st, Grants: grants, Log: log, Now: now,
		agents: map[int64]map[*agentConn]struct{}{}, byToken: map[int64]map[*agentConn]struct{}{},
		stats: map[int64]map[*conn]struct{}{}, logs: map[int64]map[*conn]struct{}{}, traffic: map[string]map[*conn]struct{}{}, pages: map[int64]map[*conn]struct{}{}, builds: map[int64]map[*conn]struct{}{}, readers: map[*conn]reader{},
		statsLease: map[int64]time.Time{}, statsSent: map[int64]time.Time{},
		tailLease: map[int64]time.Time{}, tailSent: map[int64]time.Time{},
		trafficWatch: map[string]time.Time{}, trafficServer: map[int64]time.Time{},
	}
}

func (h *Hub) now() time.Time { return h.Now() }

func add[K comparable, V comparable](m map[K]map[V]struct{}, k K, v V) {
	if m[k] == nil {
		m[k] = map[V]struct{}{}
	}
	m[k][v] = struct{}{}
}

func remove[K comparable, V comparable](m map[K]map[V]struct{}, k K, v V) {
	delete(m[k], v)
	if len(m[k]) == 0 {
		delete(m, k)
	}
}

func encode(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// toAgents sends a lease to every agent line of a server.
func (h *Hub) toAgents(serverID int64, msg any) {
	for a := range h.agents[serverID] {
		a.transmit(msg)
	}
}

func (h *Hub) toReaders(set map[*conn]struct{}, msg []byte) {
	for c := range set {
		c.send(msg)
	}
}

// Watch tells a server's agent to stream stats for Lease, at most once per
// renewGap however many people watch.
func (h *Hub) Watch(serverID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if now.Sub(h.statsSent[serverID]) < renewGap {
		return
	}
	h.statsSent[serverID] = now
	h.statsLease[serverID] = now.Add(Lease)
	h.toAgents(serverID, map[string]any{"type": "watch", "seconds": int(Lease.Seconds())})
}

// Placement is a container someone reads, as the hub needs it.
type Placement struct {
	ID          int64
	ServerID    int64
	ContainerID string
}

// Tail tells a container's agent to follow it for Lease. A new reader
// (backlog > 0) always gets through; renewals go at most once per renewGap.
func (h *Hub) Tail(p Placement, backlog int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if backlog == 0 && now.Sub(h.tailSent[p.ID]) < renewGap {
		return
	}
	h.tailSent[p.ID] = now
	h.tailLease[p.ID] = now.Add(Lease)
	h.toAgents(p.ServerID, map[string]any{"type": "tail", "container": p.ContainerID, "seconds": int(Lease.Seconds()), "backlog": backlog})
}

// WatchTraffic marks a subject's traffic, and its proxies' servers, as read.
func (h *Hub) WatchTraffic(subject string, proxies []Placement) {
	h.mu.Lock()
	defer h.mu.Unlock()
	until := h.now().Add(Lease)
	h.trafficWatch[subject] = until
	for _, p := range proxies {
		h.trafficServer[p.ServerID] = until
	}
}

func (h *Hub) trafficLive(subject string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now().Before(h.trafficWatch[subject])
}

// DisconnectToken hangs up every agent line on token, for good: called when
// the token is revoked, rather than waiting for the next recheck.
func (h *Hub) DisconnectToken(tokenID int64) {
	h.mu.Lock()
	lines := make([]*agentConn, 0, len(h.byToken[tokenID]))
	for a := range h.byToken[tokenID] {
		lines = append(lines, a)
	}
	h.mu.Unlock()
	for _, a := range lines {
		a.refuse()
	}
}

// reader is who a browser stream belongs to.
type reader struct{ user, session int64 }

// EndSession closes the streams a session opened: it signed out.
func (h *Hub) EndSession(session int64) {
	h.closeReaders(func(r reader) bool { return r.session == session })
}

// EndOtherSessions closes a user's streams but the ones keep opened: a new
// password signs every other session out.
func (h *Hub) EndOtherSessions(user, keep int64) {
	h.closeReaders(func(r reader) bool { return r.user == user && r.session != keep })
}

func (h *Hub) closeReaders(match func(reader) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, r := range h.readers {
		if match(r) {
			c.close()
		}
	}
}

// RefreshEvery is the least time between two refreshes sent to pages.
const RefreshEvery = 2 * time.Second

// Changed says something pages show has changed: a snapshot, a sync, a
// deploy's run. Open pages are told to refresh, at most once per RefreshEvery.
func (h *Hub) Changed() {
	h.mu.Lock()
	h.dirty = true
	h.mu.Unlock()
}

// BuildLog sends a build's new log text to the pages reading it.
func (h *Hub) BuildLog(deploymentID int64, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.toReaders(h.builds[deploymentID], encode(map[string]any{"type": "build", "data": text}))
}

func (h *Hub) flushRefresh() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.dirty {
		return
	}
	h.dirty = false
	h.toReaders(h.pages[0], encode(map[string]any{"type": "refresh", "data": true}))
}

// Run sweeps expired leases until ctx ends, then hangs up every line.
func (h *Hub) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	refresh := time.NewTicker(RefreshEvery)
	defer refresh.Stop()
	for {
		select {
		case <-refresh.C:
			h.flushRefresh()
		case <-ctx.Done():
			h.mu.Lock()
			for _, set := range h.agents {
				for a := range set {
					a.c.close()
				}
			}
			for _, m := range []map[int64]map[*conn]struct{}{h.stats, h.logs, h.pages} {
				for _, set := range m {
					for c := range set {
						c.close()
					}
				}
			}
			for _, set := range h.traffic {
				for c := range set {
					c.close()
				}
			}
			h.mu.Unlock()
			return
		case <-t.C:
			h.mu.Lock()
			now := h.now()
			for _, m := range []map[int64]time.Time{h.statsLease, h.statsSent, h.tailLease, h.tailSent, h.trafficServer} {
				for k, v := range m {
					if now.Sub(v) > Lease {
						delete(m, k)
					}
				}
			}
			for k, v := range h.trafficWatch {
				if now.After(v) {
					delete(h.trafficWatch, k)
				}
			}
			h.mu.Unlock()
		}
	}
}

func appKey(id int64) string { return strconv.FormatInt(id, 10) }

func nullID(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: true} }
