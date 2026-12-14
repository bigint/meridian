package hub

// An agent's live line. It rides the node's control socket, which drives an AgentLine.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/agents"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const minFrameGap = 500 * time.Millisecond
const maxMachineID = 128
const knownFor = 10 * time.Second
const maxKnown = 64

// known is a container's placement as last looked up, if it has one.
type known struct {
	at        time.Time
	found     bool
	placement uuid.UUID
	kind      proto.ContainerKind
}

// AgentLine is one agent's live line, whichever socket carries it. What it sends the agent goes
// through its outbox, so the hub can reach it too. Hello and Frame are for one goroutine; Refuse
// and Closed are safe from any.
type AgentLine struct {
	hub    *Hub
	id     ConnID
	token  agents.Token
	outbox Outbox
	server uuid.UUID
	// ready: the hello was taken.
	ready     bool
	lastStats time.Time
	// known is cached so log frames don't each ask Postgres.
	known map[string]known
}

// OpenAgentLine opens the agent's line; the socket's writer sends what the returned channel gives.
func (h *Hub) OpenAgentLine(token agents.Token, server uuid.UUID) (*AgentLine, <-chan string) {
	outbox, outgoing := newOutbox(h.shutdown)
	id := h.nextID()
	h.mu.Lock()
	h.registry.tokens.add(token.ID, id, outbox)
	h.mu.Unlock()
	line := &AgentLine{
		hub:    h,
		id:     id,
		token:  token,
		outbox: outbox,
		server: server,
		known:  map[string]known{},
	}
	return line, outgoing
}

// Closed is done once the line is: refused, or Meridian shutting down.
func (l *AgentLine) Closed() <-chan struct{} {
	return l.outbox.Done()
}

// Refuse tells the agent its token was revoked, then closes its line.
func (l *AgentLine) Refuse() {
	refuse(l.outbox)
}

// Hello takes the agent's hello. Leases sent while the agent was away were lost, so the running
// ones go out again. Once taken, a hello again changes nothing.
func (l *AgentLine) Hello(ctx context.Context, machineID string) {
	if l.ready {
		return
	}
	machine := strings.TrimSpace(machineID)
	if utf8.RuneCountInString(machine) > maxMachineID {
		machine = string([]rune(machine)[:maxMachineID])
	}
	if !l.welcome(ctx, machine) {
		l.outbox.Send(agentMessage(proto.ToNode{Type: proto.ToNodeRejected}))
		return
	}
	l.outbox.Send(agentMessage(proto.ToNode{Type: proto.ToNodeReady}))
	l.ready = true
	h := l.hub
	h.lineHere(ctx, l.server)
	h.mu.Lock()
	h.registry.agents.add(l.server, l.id, l.outbox)
	if left, ok := h.registry.leases.statsLeft(l.server, time.Now()); ok {
		l.outbox.Send(agentMessage(watchMessage(left)))
	}
	h.mu.Unlock()
	containers, err := l.containers(ctx)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for _, c := range containers {
		if left, ok := h.registry.leases.tailLeft(c.ID, now); ok {
			l.outbox.Send(agentMessage(tailMessage(c.ContainerID, left, proto.Backlog)))
		}
	}
}

// containers is the placements on the line's server.
func (l *AgentLine) containers(ctx context.Context) ([]Placement, error) {
	rows, err := l.db().Query(ctx, "SELECT id, container_id FROM placements WHERE server_id = $1", l.server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var containers []Placement
	for rows.Next() {
		c := Placement{ServerID: l.server}
		if err := rows.Scan(&c.ID, &c.ContainerID); err != nil {
			return nil, err
		}
		containers = append(containers, c)
	}
	return containers, rows.Err()
}

// welcome is whether the token still stands, its server is still there and the machine is that
// server's. A failed check is a no.
func (l *AgentLine) welcome(ctx context.Context, machine string) bool {
	if machine == "" {
		return false
	}
	token, err := agents.Get(ctx, l.db(), l.token.ID)
	if err != nil || token == nil || token.RevokedAt != nil {
		return false
	}
	var found *string
	err = l.db().QueryRow(ctx,
		"SELECT machine_id FROM servers WHERE id = $1 AND deleted_at IS NULL", l.server).Scan(&found)
	if err != nil || found == nil {
		return false
	}
	return *found == machine
}

// Frame takes a live frame; dropped until the hello is taken.
func (l *AgentLine) Frame(ctx context.Context, frame proto.AgentFrame) {
	if !l.ready {
		return
	}
	now := time.Now()
	h := l.hub
	if frame.Stats != nil {
		if !l.lastStats.IsZero() && now.Sub(l.lastStats) < minFrameGap {
			return
		}
		l.lastStats = now
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.registry.stats.has(l.server) {
			h.registry.stats.send(l.server, pageMessage("stats", parseStats(*frame.Stats)))
		}
		return
	}
	if frame.Logs == nil {
		return
	}
	batch, ok := parseLogs(*frame.Logs)
	if !ok {
		return
	}
	h.mu.Lock()
	// Nobody reads it: no need to know whose it is.
	nobody := h.registry.logs.empty() && !h.registry.leases.trafficRead(l.server, now)
	h.mu.Unlock()
	if nobody {
		return
	}
	known, ok := l.placement(ctx, batch.Container, now)
	if !ok {
		return
	}
	h.mu.Lock()
	if h.registry.logs.has(known.placement) {
		message := pageMessage("logs", Sourced{Batch: batch, Source: known.placement})
		h.registry.logs.send(known.placement, message)
	}
	h.mu.Unlock()
	if known.kind == proto.ContainerKindProxy {
		h.relayTraffic(l.server, known.placement, batch)
	}
}

// placement is the container's placement on the line's server; false when it has none or the
// lookup failed.
func (l *AgentLine) placement(ctx context.Context, container string, now time.Time) (known, bool) {
	if cached, ok := l.known[container]; ok && now.Sub(cached.at) < knownFor {
		return cached, cached.found
	}
	var id uuid.UUID
	var kind string
	err := l.db().QueryRow(ctx,
		"SELECT id, kind FROM placements WHERE server_id = $1 AND container_id = $2",
		l.server, container).Scan(&id, &kind)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return known{}, false
	}
	found := known{at: now}
	if err == nil {
		if parsed, err := proto.ParseContainerKind(kind); err == nil {
			found = known{at: now, found: true, placement: id, kind: parsed}
		}
	}
	if len(l.known) >= maxKnown {
		for key, cached := range l.known {
			if now.Sub(cached.at) >= knownFor {
				delete(l.known, key)
			}
		}
		if len(l.known) >= maxKnown {
			clear(l.known)
		}
	}
	l.known[container] = found
	return found, found.found
}

func (l *AgentLine) db() *pgxpool.Pool {
	return l.hub.store.Read()
}

// Close takes the line away; the agent's row goes too unless another line of it opened since.
func (l *AgentLine) Close() {
	h := l.hub
	h.mu.Lock()
	h.registry.tokens.remove(l.token.ID, l.id)
	gone := false
	if l.ready {
		h.registry.agents.remove(l.server, l.id)
		gone = !h.registry.agents.has(l.server)
	}
	h.mu.Unlock()
	if gone {
		h.lineGone(l.server)
	}
	l.outbox.Close()
}
