package placement

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// Fleet is the live nodes and the nodes each service is pinned to.
type Fleet struct {
	// In id order.
	Nodes []servers.Server
	// Pinned nodes, by service.
	pinned map[uuid.UUID]map[uuid.UUID]bool
	// Nodes silent so long their services go elsewhere; none until markDead says.
	dead map[uuid.UUID]bool
}

func loadFleet(ctx context.Context, db store.DB) (Fleet, error) {
	nodes, err := servers.LiveNodes(ctx, db)
	if err != nil {
		return Fleet{}, err
	}
	pins, err := Pins(ctx, db, nil)
	if err != nil {
		return Fleet{}, err
	}
	return NewFleet(nodes, pins), nil
}

// NewFleet takes the nodes in id order, and the (service, node) pins.
func NewFleet(nodes []servers.Server, pins [][2]uuid.UUID) Fleet {
	pinned := map[uuid.UUID]map[uuid.UUID]bool{}
	for _, pin := range pins {
		service, server := pin[0], pin[1]
		if pinned[service] == nil {
			pinned[service] = map[uuid.UUID]bool{}
		}
		pinned[service][server] = true
	}
	return Fleet{
		Nodes:  nodes,
		pinned: pinned,
		dead:   map[uuid.UUID]bool{},
	}
}

// markDead marks the nodes silent past presence's dead limit, as their times read now.
func (f *Fleet) markDead(now time.Time, started presence.Started) {
	dead := map[uuid.UUID]bool{}
	for _, n := range f.Nodes {
		if presence.Dead(n.LastSeenAt, n.NodeSeenAt, now, started) {
			dead[n.ID] = true
		}
	}
	f.dead = dead
}

// alive is the nodes not dead.
func (f *Fleet) alive() []*servers.Server {
	var alive []*servers.Server
	for i := range f.Nodes {
		if !f.dead[f.Nodes[i].ID] {
			alive = append(alive, &f.Nodes[i])
		}
	}
	return alive
}

// Judge marks the dead nodes by what this replica last heard, the way placement does.
func (f *Fleet) Judge(p *presence.Presence, started presence.Started) {
	p.OverlayAll(f.Nodes)
	f.markDead(store.Now(), started)
}

// AliveIn is how many nodes in the region are not dead.
func (f *Fleet) AliveIn(region string) int {
	count := 0
	for _, n := range f.alive() {
		if n.Region != nil && *n.Region == region {
			count++
		}
	}
	return count
}

func (f *Fleet) Node(id uuid.UUID) (servers.Server, bool) {
	for _, n := range f.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return servers.Server{}, false
}

// Targets is the live nodes of the deployment's list, else of the service's pins; one only with a
// volume.
func (f *Fleet) Targets(service uuid.UUID, nodes []uuid.UUID, withVolume bool) []uuid.UUID {
	live := func(named func(uuid.UUID) bool) []uuid.UUID {
		var out []uuid.UUID
		for _, n := range f.Nodes {
			if named(n.ID) {
				out = append(out, n.ID)
			}
		}
		return out
	}
	out := live(func(id uuid.UUID) bool { return slices.Contains(nodes, id) })
	if len(out) == 0 {
		if pinned, ok := f.pinned[service]; ok {
			out = live(func(id uuid.UUID) bool { return pinned[id] })
		}
	}
	if withVolume && len(out) > 1 {
		out = out[:1]
	}
	return out
}

// liveIDs is the nodes a deployment may keep: alive, not deleted.
func (f *Fleet) liveIDs() []uuid.UUID {
	ids := []uuid.UUID{}
	for _, n := range f.alive() {
		ids = append(ids, n.ID)
	}
	return ids
}

// Pins is (service, node) for the services given, or for all when only is nil.
func Pins(ctx context.Context, db store.DB, only []uuid.UUID) ([][2]uuid.UUID, error) {
	rows, err := db.Query(ctx,
		`SELECT service_id, server_id FROM service_nodes
           WHERE ($1::uuid[] IS NULL OR service_id = ANY($1))`,
		orNull(only),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pins [][2]uuid.UUID
	for rows.Next() {
		var pin [2]uuid.UUID
		if err := rows.Scan(&pin[0], &pin[1]); err != nil {
			return nil, err
		}
		pins = append(pins, pin)
	}
	return pins, rows.Err()
}

// orNull is SQL NULL for nil, meaning every one, and the ids otherwise.
func orNull(only []uuid.UUID) any {
	if only == nil {
		return nil
	}
	return only
}
