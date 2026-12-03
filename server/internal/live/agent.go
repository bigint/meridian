package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// Protocol is the WebSocket subprotocol of an agent's line.
	Protocol  = "meridian-agent.v1"
	pingEvery = 3 * time.Second
	// minFrameGap is the least time between two stats frames passed on.
	minFrameGap = 500 * time.Millisecond
	// maxLogFrames is how many log frames an agent may send a second. An
	// agent sends a batch per container at most every 250 ms and tails at
	// most 20 containers: 80 a second at full tilt.
	maxLogFrames = 100
	recheckToken = time.Minute
	agentReadMax = 4 << 20
)

// agentConn is one agent's line.
type agentConn struct {
	hub      *Hub
	c        *conn
	token    db.AgentToken
	serverID int64 // set once the agent's hello is accepted

	lastStats time.Time
	logFrames []time.Time
}

// transmit sends a message to the agent, once its hello is accepted.
func (a *agentConn) transmit(msg any) {
	if a.serverID == 0 {
		return
	}
	a.c.send(encode(msg))
}

// refuse tells the agent not to come back, then hangs up.
func (a *agentConn) refuse() {
	a.c.send(encode(map[string]any{"type": "refused"}))
	go func() {
		time.Sleep(200 * time.Millisecond)
		a.c.close()
	}()
}

// hello is the agent's first message: the server it runs on.
type hello struct {
	Type      string `json:"type"`
	MachineID string `json:"machine_id"`
}

// ServeAgent is /agent/live, an agent's line: a WebSocket of JSON messages.
// The agent says hello with its machine ID; the server answers ready, or
// rejected for a server it doesn't know yet. Then the server sends watch,
// tail and ping messages, and the agent sends stats and log frames. A
// connection with an Authorization header is an agent and nothing else;
// there is no fallback to a session cookie.
func (h *Hub) ServeAgent(w http.ResponseWriter, r *http.Request) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	token, found, err := agents.Find(r.Context(), db.New(h.Store.ReadDB()), strings.TrimSpace(value))
	if err != nil {
		h.Log.Error("agent line token check failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !found {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Protocol}})
	if err != nil {
		return
	}
	ws.SetReadLimit(agentReadMax)
	a := &agentConn{hub: h, c: newConn(), token: token}
	h.mu.Lock()
	add(h.byToken, token.ID, a)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		remove(h.byToken, token.ID, a)
		if a.serverID != 0 {
			remove(h.agents, a.serverID, a)
		}
		h.mu.Unlock()
		a.c.close()
		ws.CloseNow()
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		<-a.c.closed
		cancel()
	}()
	go h.writeLoop(ctx, ws, a.c, true)
	go a.recheck(ctx)

	for {
		_, raw, err := ws.Read(ctx)
		if err != nil {
			return
		}
		h.mu.Lock()
		ready := a.serverID != 0
		h.mu.Unlock()
		if ready {
			a.frame(ctx, raw)
			continue
		}
		var hi hello
		if json.Unmarshal(raw, &hi) == nil && hi.Type == "hello" {
			a.hello(ctx, hi.MachineID)
		}
	}
}

// writeLoop writes what the outbox holds, with a ping every pingEvery when
// pings is set, so an agent can tell a quiet line from a dead one.
func (h *Hub) writeLoop(ctx context.Context, ws *websocket.Conn, c *conn, pings bool) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.closed:
			// Flush what was queued last (a disconnect), then stop.
			for {
				select {
				case msg := <-c.out:
					wctx, cancel := context.WithTimeout(context.Background(), time.Second)
					_ = ws.Write(wctx, websocket.MessageText, msg)
					cancel()
				default:
					return
				}
			}
		case msg := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.close()
				return
			}
		case <-t.C:
			if pings {
				c.send(encode(map[string]any{"type": "ping"}))
			}
		}
	}
}

// recheck hangs up the line once its token is revoked.
func (a *agentConn) recheck(ctx context.Context) {
	t := time.NewTicker(recheckToken)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			active, err := db.New(a.hub.Store.ReadDB()).IsAgentTokenActive(ctx, a.token.ID)
			if err == nil && !active {
				a.refuse()
				return
			}
		}
	}
}

// hello accepts the line for a server the agent has created with a first
// snapshot, and that its token speaks for.
func (a *agentConn) hello(ctx context.Context, machineID string) {
	h := a.hub
	reject := func() { a.c.send(encode(map[string]any{"type": "rejected"})) }
	machine := strings.TrimSpace(machineID)
	if r := []rune(machine); len(r) > 128 {
		machine = string(r[:128])
	}
	serverID, err := a.findServer(ctx, machine)
	if err != nil || serverID == 0 {
		reject()
		return
	}
	a.c.send(encode(map[string]any{"type": "ready"}))

	h.mu.Lock()
	a.serverID = serverID
	add(h.agents, serverID, a)
	now := h.now()
	if left := h.statsLease[serverID].Sub(now); left > 0 {
		a.transmit(map[string]any{"type": "watch", "seconds": int((left + time.Second - 1) / time.Second)})
	}
	h.mu.Unlock()
	// A tail sent while the agent was away was lost: send one, with
	// history, for each of the server's containers someone still reads.
	rows, err := db.New(h.Store.ReadDB()).ListContainersOfServer(ctx, serverID)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range rows {
		if left := h.tailLease[p.ID].Sub(h.now()); left > 0 {
			a.transmit(map[string]any{"type": "tail", "container": p.ContainerID, "seconds": int((left + time.Second - 1) / time.Second), "backlog": Backlog})
		}
	}
}

func (a *agentConn) findServer(ctx context.Context, machine string) (int64, error) {
	if machine == "" {
		return 0, nil
	}
	q := db.New(a.hub.Store.ReadDB())
	token, err := q.GetAgentToken(ctx, a.token.ID)
	if err != nil || token.RevokedAt.Valid {
		return 0, err
	}
	var server db.Server
	if token.ServerID.Valid {
		server, err = q.GetServer(ctx, token.ServerID.Int64)
	} else {
		server, err = q.GetServerByMachineID(ctx, sql.NullString{String: machine, Valid: true})
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil || server.MachineID.String != machine {
		return 0, err
	}
	if token.Fleet {
		n, err := q.CountActiveTokensForServer(ctx, sql.NullInt64{Int64: server.ID, Valid: true})
		if err != nil || n > 0 {
			return 0, err
		}
	}
	return server.ID, nil
}

// frame takes one frame from the agent: stats for its watchers, a log batch
// for its readers. Only containers on the agent's own server are relayed.
func (a *agentConn) frame(ctx context.Context, data []byte) {
	h := a.hub
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return
	}
	var action string
	_ = json.Unmarshal(raw["action"], &action)
	now := h.now()
	switch action {
	case "stats":
		if !a.lastStats.IsZero() && now.Sub(a.lastStats) < minFrameGap {
			return
		}
		frame, ok := ParseStats(raw)
		if !ok {
			return
		}
		a.lastStats = now
		msg := encode(map[string]any{"type": "stats", "data": frame})
		h.mu.Lock()
		h.toReaders(h.stats[a.serverID], msg)
		h.mu.Unlock()
	case "logs":
		// A chatty or broken agent can't flood the hub: past this, frames are dropped.
		kept := a.logFrames[:0]
		for _, t := range a.logFrames {
			if now.Sub(t) < time.Second {
				kept = append(kept, t)
			}
		}
		a.logFrames = kept
		if len(a.logFrames) >= maxLogFrames {
			return
		}
		a.logFrames = append(a.logFrames, now)
		batch, ok := ParseLogs(raw)
		if !ok {
			return
		}
		p, err := db.New(h.Store.ReadDB()).GetPlacementByContainer(ctx, db.GetPlacementByContainerParams{ServerID: a.serverID, ContainerID: batch.Container})
		if err != nil {
			return
		}
		msg := encode(map[string]any{"type": "logs", "data": withSource(batch, p.ID)})
		h.mu.Lock()
		h.toReaders(h.logs[p.ID], msg)
		h.mu.Unlock()
		if p.Kind == "proxy" {
			h.relayTraffic(a.serverID, p.ID, batch)
		}
	}
}

type sourced struct {
	Batch
	Source int64 `json:"source"`
}

func withSource(b Batch, id int64) sourced { return sourced{Batch: b, Source: id} }
