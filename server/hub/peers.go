package hub

// Live data across replicas. An agent's line reaches one replica; a browser that wants its stats,
// logs or traffic may be on another. Each replica notes in Postgres where peers reach it and which
// agents' lines it holds. A replica asks the one holding a line, over a peer link, to lease what
// its browsers want, and that one sends the frames back on the link, each after a line naming
// what it is for.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/server/config"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const PeerPath = "/agent/peer"

// How often a replica says it is here, and forgets replicas long gone.
const heartbeat = 10 * time.Second

// GoneAfter: a replica not heard from for this long holds no line.
const GoneAfter = "1 minute"

const forgetAfter = "1 hour"

// Lines move rarely: who holds one is looked up again this often.
const ownerFor = 10 * time.Second

const maxOwners = 10_000
const linkIdle = time.Minute
const dialTimeout = 10 * time.Second
const peersSweepEvery = 5 * time.Second
const asksBuffer = 256
const maxAsk = 4096

// What a link reads from a peer at most.
const peerReadLimit = 64 << 20

// replica is this replica, as its peers know it.
type replica struct {
	ID  uuid.UUID
	URL string
	// What a peer shows to be one: every replica derives it from the same secret key.
	Key string
}

func newReplica(cfg *config.Config) replica {
	mac := hmac.New(sha256.New, []byte(cfg.SecretKey))
	mac.Write([]byte("meridian peer"))
	var id uuid.UUID
	_, _ = rand.Read(id[:])
	return replica{
		ID:  id,
		URL: strings.TrimRight(cfg.PeerURL.String(), "/"),
		Key: hex.EncodeToString(mac.Sum(nil)),
	}
}

// ask is what a replica asks of the one holding a line: what its browsers want, renewed as they
// do. One of its members is set.
type ask struct {
	Watch *watchAsk `json:"watch,omitempty"`
	Tail  *tailAsk  `json:"tail,omitempty"`
}

type watchAsk struct {
	Server uuid.UUID `json:"server"`
}

type tailAsk struct {
	Placement uuid.UUID `json:"placement"`
	Server    uuid.UUID `json:"server"`
	Container string    `json:"container"`
	Backlog   uint32    `json:"backlog"`
	// Traffic takes the proxy's requests, not its logs.
	Traffic bool `json:"traffic"`
}

// server is the server whose agent the ask is for.
func (a ask) server() uuid.UUID {
	if a.Watch != nil {
		return a.Watch.Server
	}
	return a.Tail.Server
}

type peer struct {
	ID  uuid.UUID
	URL string
}

// heldKind is which set a peer's link holds a lease in.
type heldKind int

const (
	heldStats heldKind = iota
	heldLogs
	heldTraffic
)

type held struct {
	kind heldKind
	key  uuid.UUID
}

// owner is the replica holding a server's line, as last looked up; peer is nil when none does.
type owner struct {
	peer  *peer
	found time.Time
}

// link is the asks waiting for one peer's link, and whether the link has ended.
type link struct {
	asked  chan string
	closed atomic.Bool
}

func (h *Hub) ask(ask ask) {
	h.asks.push(ask)
}

// lineHere notes the line of the server is this replica's now.
func (h *Hub) lineHere(ctx context.Context, server uuid.UUID) {
	_, err := h.store.Notes().Exec(ctx,
		`INSERT INTO agent_lines (server_id, replica_id) VALUES ($1, $2)
             ON CONFLICT (server_id) DO UPDATE SET replica_id = excluded.replica_id`,
		server, h.Replica())
	if err != nil {
		slog.Warn("live: couldn't note an agent's line", "error", err.Error())
	}
}

// lineGone forgets the line, unless another replica took it since.
func (h *Hub) lineGone(server uuid.UUID) {
	go func() {
		_, _ = h.store.Notes().Exec(context.Background(),
			"DELETE FROM agent_lines WHERE server_id = $1 AND replica_id = $2",
			server, h.Replica())
	}()
}

func (h *Hub) askPeers(ctx context.Context) {
	owners := map[uuid.UUID]owner{}
	links := map[uuid.UUID]*link{}
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	// Once now, then every heartbeat.
	h.heartbeat(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			h.heartbeat(ctx)
			for id, link := range links {
				if link.closed.Load() {
					delete(links, id)
				}
			}
			continue
		case <-h.asks.ready:
		}
		for _, ask := range h.asks.take() {
			if ctx.Err() != nil {
				return
			}
			h.askPeer(ctx, ask, owners, links)
		}
	}
}

func (h *Hub) askPeer(ctx context.Context, ask ask, owners map[uuid.UUID]owner, links map[uuid.UUID]*link) {
	server := ask.server()
	known, ok := owners[server]
	if !ok || time.Since(known.found) >= ownerFor {
		if len(owners) >= maxOwners {
			clear(owners)
		}
		known = owner{peer: h.lineOwner(ctx, server), found: time.Now()}
		owners[server] = known
	}
	if known.peer == nil || known.peer.ID == h.Replica() {
		return
	}
	peer := *known.peer
	l, ok := links[peer.ID]
	if !ok || l.closed.Load() {
		l = &link{asked: make(chan string, asksBuffer)}
		go h.linkTo(ctx, peer, l)
		links[peer.ID] = l
	}
	// Strings and ids only: it always encodes.
	text, _ := json.Marshal(ask)
	select {
	case l.asked <- string(text):
	default:
	}
}

func (h *Hub) heartbeat(ctx context.Context) {
	if err := h.sayHere(ctx); err != nil {
		slog.Warn("live: couldn't tell the other replicas it is here", "error", err.Error())
	}
}

func (h *Hub) sayHere(ctx context.Context) error {
	replica := h.replica
	db := h.store.Notes()
	_, err := db.Exec(ctx,
		`INSERT INTO replicas (id, url, seen_at) VALUES ($1, $2, now())
                 ON CONFLICT (id) DO UPDATE SET url = excluded.url, seen_at = excluded.seen_at`,
		replica.ID, replica.URL)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, "DELETE FROM replicas WHERE seen_at < now() - $1::interval", forgetAfter)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, "DELETE FROM agent_lines WHERE replica_id NOT IN (SELECT id FROM replicas)")
	return err
}

// lineOwner is the replica holding the server's line; nil when none does or the lookup failed.
func (h *Hub) lineOwner(ctx context.Context, server uuid.UUID) *peer {
	var peer peer
	err := h.store.Read().QueryRow(ctx,
		`SELECT replicas.id, replicas.url FROM agent_lines
               JOIN replicas ON replicas.id = agent_lines.replica_id
             WHERE agent_lines.server_id = $1
               AND replicas.seen_at > now() - $2::interval`,
		server, GoneAfter).Scan(&peer.ID, &peer.URL)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		slog.Warn("live: couldn't find whose line it is", "error", err.Error())
		return nil
	}
	return &peer
}

// linkTo runs a link to the peer. It ends once idle, closed or failed; the next ask makes it
// again.
func (h *Hub) linkTo(ctx context.Context, peer peer, l *link) {
	defer l.closed.Store(true)
	url := "ws" + strings.TrimPrefix(peer.URL, "http") + PeerPath
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	ws, _, err := websocket.Dial(dialCtx, url, &websocket.DialOptions{
		HTTPHeader:      http.Header{"Authorization": {h.PeerBearer()}},
		CompressionMode: websocket.CompressionDisabled,
	})
	cancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			slog.Warn("live: a peer didn't answer", "peer", peer.URL)
			return
		}
		slog.Warn("live: couldn't reach a peer", "peer", peer.URL, "error", err.Error())
		return
	}
	ws.SetReadLimit(peerReadLimit)
	linkCtx, stop := context.WithCancel(ctx)
	defer stop()
	received := make(chan string)
	go func() {
		defer stop()
		for {
			kind, data, err := ws.Read(linkCtx)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				continue
			}
			select {
			case received <- string(data):
			case <-linkCtx.Done():
				return
			}
		}
	}()
	idle := time.NewTimer(linkIdle)
	defer idle.Stop()
loop:
	for {
		select {
		case <-linkCtx.Done():
			break loop
		case <-idle.C:
			break loop
		case ask := <-l.asked:
			idle.Reset(linkIdle)
			writeCtx, cancel := context.WithTimeout(linkCtx, writeTimeout)
			err := ws.Write(writeCtx, websocket.MessageText, []byte(ask))
			cancel()
			if err != nil {
				break loop
			}
		case text := <-received:
			h.delivered(text)
		}
	}
	l.closed.Store(true)
	_ = ws.Close(websocket.StatusNormalClosure, "")
	stop()
}

// delivered sends a frame from a peer, after its first line, to this replica's browsers as if its
// own.
func (h *Hub) delivered(text string) {
	head, frame, ok := strings.Cut(text, "\n")
	if !ok {
		return
	}
	kind, key, _ := strings.Cut(head, " ")
	h.mu.Lock()
	defer h.mu.Unlock()
	switch kind {
	case "stats":
		if server, err := uuid.Parse(key); err == nil {
			h.registry.stats.sendRelayed(server, frame)
		}
	case "logs":
		if placement, err := uuid.Parse(key); err == nil {
			h.registry.logs.sendRelayed(placement, frame)
		}
	case "traffic":
		h.registry.traffic.sendRelayed(struct{}{}, frame)
	}
}

// servePeer serves a peer's link: what it asks is leased here, and the frames go back to it.
func (h *Hub) servePeer(ws *websocket.Conn) {
	id := h.nextID()
	outbox, outgoing := newOutbox(h.shutdown)
	holding := map[held]time.Time{}
	sweep := time.NewTicker(peersSweepEvery)
	defer sweep.Stop()
	readCtx, stopReading := context.WithCancel(context.Background())
	defer stopReading()
	received := make(chan string)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			kind, data, err := ws.Read(readCtx)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				continue
			}
			select {
			case received <- string(data):
			case <-readCtx.Done():
				return
			}
		}
	}()
loop:
	for {
		select {
		case <-outbox.Done():
			Flush(ws, outgoing)
			break loop
		case message := <-outgoing:
			if !Write(ws, message) {
				break loop
			}
		case <-sweep.C:
			now := time.Now()
			h.mu.Lock()
			for key, until := range holding {
				if !until.After(now) {
					h.registry.forget(key, id)
					delete(holding, key)
				}
			}
			h.mu.Unlock()
		case text := <-received:
			var ask ask
			if err := json.Unmarshal([]byte(text), &ask); err == nil {
				h.asked(ask, id, outbox, holding)
			}
		case <-readDone:
			break loop
		}
	}
	h.mu.Lock()
	for key := range holding {
		h.registry.forget(key, id)
	}
	h.mu.Unlock()
	outbox.Close()
	stopReading()
	_ = ws.CloseNow()
}

func (h *Hub) asked(ask ask, id ConnID, outbox Outbox, holding map[held]time.Time) {
	now := time.Now()
	switch {
	case ask.Watch != nil:
		server := ask.Watch.Server
		h.mu.Lock()
		h.registry.stats.add(server, id, outbox.tagged("stats "+server.String()))
		h.mu.Unlock()
		holding[held{kind: heldStats, key: server}] = now.Add(lease)
		h.watchHere(server)
	case ask.Tail != nil:
		tail := ask.Tail
		h.mu.Lock()
		if tail.Traffic {
			h.registry.leases.watchTraffic([]uuid.UUID{tail.Server}, now)
			h.registry.traffic.add(struct{}{}, id, outbox.tagged("traffic"))
			holding[held{kind: heldTraffic}] = now.Add(lease)
		} else {
			h.registry.logs.add(tail.Placement, id, outbox.tagged("logs "+tail.Placement.String()))
			holding[held{kind: heldLogs, key: tail.Placement}] = now.Add(lease)
		}
		h.mu.Unlock()
		placement := Placement{ID: tail.Placement, ServerID: tail.Server, ContainerID: tail.Container}
		h.tailHere(placement, tail.Backlog)
	}
}

// forget takes a peer's link out of the set it held a lease in.
func (r *registry) forget(key held, id ConnID) {
	switch key.kind {
	case heldStats:
		r.stats.remove(key.key, id)
	case heldLogs:
		r.logs.remove(key.key, id)
	case heldTraffic:
		r.traffic.remove(struct{}{}, id)
	}
}

func isPeer(replica replica, headers http.Header) bool {
	given, _ := strings.CutPrefix(headers.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(given), []byte(replica.Key)) == 1
}

func (h *Hub) handlePeer(w http.ResponseWriter, r *http.Request) error {
	if !h.IsPeer(r.Header) {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	// Accept answers a request that isn't an upgrade itself.
	ws, err := Accept(w, r, maxAsk, nil)
	if err != nil {
		return nil
	}
	h.servePeer(ws)
	return nil
}
