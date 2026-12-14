// Package presence keeps the liveness heard from agents and nodes in memory, not in a write per
// snapshot or poll. Reads take the newer of this and Postgres; Presence.WriteBack checkpoints it
// in one statement per table.
package presence

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"slices"
	"sync"
	"time"

	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
)

// Default is the process's one presence, as there is one store per process.
var Default = &Presence{servers: map[uuid.UUID]*entry{}}

// Seen is what is known of a server's liveness.
type Seen struct {
	// The snapshot agent's last word.
	Agent *time.Time
	// meridian-node's last word.
	Node *time.Time
}

// Over is the newer of each time here and in Postgres.
func (s Seen) Over(agent *time.Time, node *time.Time) Seen {
	return Seen{Agent: later(s.Agent, agent), Node: later(s.Node, node)}
}

// later is the later of two times, where none is earliest.
func later(a *time.Time, b *time.Time) *time.Time {
	if a == nil {
		return b
	}
	if b == nil || !b.After(*a) {
		return a
	}
	return b
}

func sameTime(a *time.Time, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

type heard struct {
	Seen       Seen
	MemoryFree *int64
	// The root filesystem's used and free bytes.
	Disk *[2]int64
	// Moves with every telemetry batch, so it is never a change to write at once.
	Collect    jsontext.Value
	Connectors *time.Time
}

func (h heard) equal(other heard) bool {
	return sameTime(h.Seen.Agent, other.Seen.Agent) &&
		sameTime(h.Seen.Node, other.Seen.Node) &&
		sameInt(h.MemoryFree, other.MemoryFree) &&
		sameDisk(h.Disk, other.Disk) &&
		(h.Collect == nil) == (other.Collect == nil) && bytes.Equal(h.Collect, other.Collect) &&
		sameTime(h.Connectors, other.Connectors)
}

func sameInt(a *int64, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameDisk(a *[2]int64, b *[2]int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type entry struct {
	Heard heard
	// What Postgres has, as far as this process knows.
	Written heard
	// As last announced: the agent's and the node's.
	Live [2]bool
	// When the node spoke again after going quiet, as far as this process saw.
	Back *time.Time
}

func (e *entry) unwritten() bool {
	return !e.Heard.equal(e.Written)
}

// Presence is what this process heard of every server.
type Presence struct {
	mu      sync.Mutex
	servers map[uuid.UUID]*entry
}

// lookup is the server's entry, made if new; the lock is held.
func (p *Presence) lookup(server uuid.UUID) *entry {
	e, ok := p.servers[server]
	if !ok {
		e = &entry{}
		p.servers[server] = e
	}
	return e
}

func (p *Presence) HeardAgent(server uuid.UUID, at time.Time, memoryFree *int64, disk *[2]int64, collect jsontext.Value) {
	p.mu.Lock()
	defer p.mu.Unlock()
	heard := &p.lookup(server).Heard
	heard.Seen.Agent = later(heard.Seen.Agent, &at)
	if memoryFree != nil {
		free := *memoryFree
		heard.MemoryFree = &free
	}
	if disk != nil {
		used := *disk
		heard.Disk = &used
	}
	if collect != nil {
		heard.Collect = collect
	}
}

func (p *Presence) HeardNode(server uuid.UUID, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry := p.lookup(server)
	if returned(entry.Heard.Seen.Node, at) {
		entry.Back = &at
	}
	entry.Heard.Seen.Node = later(entry.Heard.Seen.Node, &at)
}

// Back is when the server's node spoke again after going quiet: it needs a moment to take up its
// work.
func (p *Presence) Back(server uuid.UUID) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.servers[server]
	if !ok || entry.Back == nil {
		return time.Time{}, false
	}
	return *entry.Back, true
}

// HeardConnectors notes the node reported the connectors it runs, and they are the ones Postgres
// has.
func (p *Presence) HeardConnectors(server uuid.UUID, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	heard := &p.lookup(server).Heard
	heard.Connectors = later(heard.Connectors, &at)
}

func (p *Presence) Seen(server uuid.UUID) Seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.servers[server]
	if !ok {
		return Seen{}
	}
	return entry.Heard.Seen
}

func (p *Presence) Overlay(server *servers.Server) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.servers[server.ID]; ok {
		apply(&entry.Heard, server)
	}
}

func (p *Presence) OverlayAll(servers []servers.Server) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range servers {
		if entry, ok := p.servers[servers[i].ID]; ok {
			apply(&entry.Heard, &servers[i])
		}
	}
}

// Seed adds what Postgres knows, so a server that never speaks again still goes quiet.
func (p *Presence) Seed(ctx context.Context, st *store.Store) error {
	rows, err := st.Read().Query(ctx,
		"SELECT id, last_seen_at, node_seen_at FROM servers WHERE deleted_at IS NULL")
	if err != nil {
		return err
	}
	type seeded struct {
		ID    uuid.UUID
		Agent *time.Time
		Node  *time.Time
	}
	found := []seeded{}
	for rows.Next() {
		var row seeded
		if err := rows.Scan(&row.ID, &row.Agent, &row.Node); err != nil {
			rows.Close()
			return err
		}
		found = append(found, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, row := range found {
		entry := p.lookup(row.ID)
		// Another replica heard it come back.
		if row.Node != nil && returned(entry.Heard.Seen.Node, *row.Node) {
			back := *row.Node
			entry.Back = &back
		}
		entry.Heard.Seen = entry.Heard.Seen.Over(row.Agent, row.Node)
		entry.Written.Seen = Seen{Agent: row.Agent, Node: row.Node}
	}
	return nil
}

// Flips judges every server again: the ones that went quiet or came back. It drops quiet ones
// already written.
func (p *Presence) Flips(judge func(Seen) (bool, bool)) []uuid.UUID {
	p.mu.Lock()
	defer p.mu.Unlock()
	flipped := []uuid.UUID{}
	for id, entry := range p.servers {
		agent, node := judge(entry.Heard.Seen)
		live := [2]bool{agent, node}
		if live != entry.Live {
			entry.Live = live
			flipped = append(flipped, id)
		}
		if live == [2]bool{false, false} && !entry.unwritten() {
			delete(p.servers, id)
		}
	}
	return flipped
}

type write struct {
	ID         uuid.UUID
	Heard      heard
	Connectors bool
}

// WriteBack shares the write lock like a scoped writer: it only raises times and sets what memory
// has newer, so it runs beside scoped writers, while a global writer, which may lock servers rows
// in any order, never runs beside it. Only what changed since the last one is written; what
// changes while it runs waits for the next one.
func (p *Presence) WriteBack(ctx context.Context, st *store.Store) error {
	p.mu.Lock()
	servers := []write{}
	for id, entry := range p.servers {
		if !entry.unwritten() {
			continue
		}
		connectors := !sameTime(entry.Heard.Connectors, entry.Written.Connectors)
		servers = append(servers, write{ID: id, Heard: entry.Heard, Connectors: connectors})
	}
	p.mu.Unlock()
	if len(servers) == 0 {
		return nil
	}
	// One order for every writer of these rows, so two never wait on each other in a ring.
	slices.SortFunc(servers, func(a, b write) int { return bytes.Compare(a.ID[:], b.ID[:]) })

	tx, err := st.Shared(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := writeServers(ctx, tx, servers); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, server := range servers {
		if entry, ok := p.servers[server.ID]; ok {
			entry.Written = server.Heard
		}
	}
	return nil
}

// returned is whether a word at `at` ends a silence: none before it, or the last one too
// long ago to count.
func returned(last *time.Time, at time.Time) bool {
	return last == nil || at.Sub(*last) > StaleAfter
}

func writeServers(ctx context.Context, tx store.Tx, servers []write) error {
	ids := make([]uuid.UUID, 0, len(servers))
	agents := make([]*time.Time, 0, len(servers))
	nodes := make([]*time.Time, 0, len(servers))
	memory := make([]*int64, 0, len(servers))
	diskUsed := make([]*int64, 0, len(servers))
	diskFree := make([]*int64, 0, len(servers))
	collect := make([]*string, 0, len(servers))
	for _, server := range servers {
		h := server.Heard
		ids = append(ids, server.ID)
		agents = append(agents, h.Seen.Agent)
		nodes = append(nodes, h.Seen.Node)
		memory = append(memory, h.MemoryFree)
		if h.Disk != nil {
			used, free := h.Disk[0], h.Disk[1]
			diskUsed = append(diskUsed, &used)
			diskFree = append(diskFree, &free)
		} else {
			diskUsed = append(diskUsed, nil)
			diskFree = append(diskFree, nil)
		}
		if h.Collect != nil {
			text := string(h.Collect)
			collect = append(collect, &text)
		} else {
			collect = append(collect, nil)
		}
	}
	_, err := tx.Exec(ctx,
		`UPDATE servers SET last_seen_at = GREATEST(servers.last_seen_at, h.agent),
           node_seen_at = GREATEST(servers.node_seen_at, h.node),
           memory_free = COALESCE(h.memory_free, servers.memory_free),
           disk_used = COALESCE(h.disk_used, servers.disk_used),
           disk_free = COALESCE(h.disk_free, servers.disk_free),
           collect_health = COALESCE(h.collect, servers.collect_health)
         FROM UNNEST($1::UUID[], $2::TIMESTAMPTZ[], $3::TIMESTAMPTZ[], $4::BIGINT[], $5::JSONB[],
                     $6::BIGINT[], $7::BIGINT[])
           AS h (id, agent, node, memory_free, collect, disk_used, disk_free)
         WHERE servers.id = h.id`,
		ids, agents, nodes, memory, collect, diskUsed, diskFree)
	if err != nil {
		return err
	}

	reportIDs := []uuid.UUID{}
	ats := []time.Time{}
	for _, server := range servers {
		if server.Connectors && server.Heard.Connectors != nil {
			reportIDs = append(reportIDs, server.ID)
			ats = append(ats, *server.Heard.Connectors)
		}
	}
	if len(reportIDs) == 0 {
		return nil
	}
	// Only servers still here: a removed one's row went with it.
	_, err = tx.Exec(ctx,
		`INSERT INTO tunnel_reports (server_id, reported_at)
         SELECT h.id, h.at FROM UNNEST($1::UUID[], $2::TIMESTAMPTZ[]) AS h (id, at)
           JOIN servers ON servers.id = h.id
         ORDER BY h.id
         ON CONFLICT (server_id) DO UPDATE
           SET reported_at = GREATEST(tunnel_reports.reported_at, excluded.reported_at)`,
		reportIDs, ats)
	return err
}

func apply(heard *heard, server *servers.Server) {
	server.LastSeenAt = later(server.LastSeenAt, heard.Seen.Agent)
	server.NodeSeenAt = later(server.NodeSeenAt, heard.Seen.Node)
	if heard.MemoryFree != nil {
		server.MemoryFree = heard.MemoryFree
	}
	if heard.Collect != nil {
		server.CollectHealth = bytes.Clone(heard.Collect)
	}
}
