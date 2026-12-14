// Package world keeps a copy of the rows desired state reads, and the Targets built from them, so
// desired state is built from memory, not Postgres. Triggers note every change to those rows in
// `changes`; the feed takes them in order and reloads only the keys they name.
package world

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"

	"github.com/bigint/meridian/server/edge"
)

// World is desired state's copy of the rows; replaced whole, never changed in place.
type World struct {
	// The last change taken; replicas that took the same changes have the same version.
	version int64
	Targets *placement.Targets
	// Every server not deleted; the live nodes among them are the fleet's.
	servers  map[uuid.UUID]*servers.Server
	services map[uuid.UUID]*Service
	// By server, in unit key order.
	reported map[uuid.UUID][]Reported
	// Volumes removed, or whose service was deleted, by volume id.
	dropped map[uuid.UUID]dropped
	// The edge address and what edges last found probing each other.
	edge   edge.Settings
	probes []edge.Probe
	// Issued certificates, by name: what edges serve.
	certificates []proto.CertRef
}

// Service is what a node's unit needs of its service.
type Service struct {
	Named service.Named
	// The deployment that runs, or is going out.
	Current *deploy.Deployment
	// The first is its public one.
	Domains     []string
	Credentials *service.Sealed
	placed      placement.Placed
	pins        []uuid.UUID
}

// dropped is a volume nodes delete once nothing mounts it.
type dropped struct {
	Service uuid.UUID
	At      time.Time
}

// Reported is a unit as its node last reported it.
type Reported struct {
	UnitKey string
	Status  proto.UnitStatus
	Address *string
}

// Server is the server, if it is not deleted.
func (w *World) Server(id uuid.UUID) (*servers.Server, bool) {
	server, ok := w.servers[id]
	return server, ok
}

// ServerList is every server not deleted, by id.
func (w *World) ServerList() []servers.Server {
	out := make([]servers.Server, 0, len(w.servers))
	for _, s := range w.servers {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b servers.Server) int { return placement.CompareUUID(a.ID, b.ID) })
	return out
}

// Servers is every server not deleted, in no order.
func (w *World) Servers() []*servers.Server {
	return slices.Collect(maps.Values(w.servers))
}

// Service is the service, if it is still here.
func (w *World) Service(id uuid.UUID) (*Service, bool) {
	svc, ok := w.services[id]
	return svc, ok
}

// Reported is the units the server last reported, in unit key order.
func (w *World) Reported(server uuid.UUID) []Reported {
	return w.reported[server]
}

// Dropped is the volumes nodes still drop, in id order.
func (w *World) Dropped(now time.Time) []uuid.UUID {
	since := now.Add(-service.DropVolumesFor)
	out := []uuid.UUID{}
	for id, dropped := range w.dropped {
		if !dropped.At.Before(since) {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, placement.CompareUUID)
	return out
}

// Certificates is every issued certificate, by name.
func (w *World) Certificates() []proto.CertRef {
	return w.certificates
}

// Edge is the edge settings.
func (w *World) Edge() edge.Settings {
	return w.edge
}

// Probes is what edges last found probing each other.
func (w *World) Probes() []edge.Probe {
	return w.probes
}

func buildTargets(all map[uuid.UUID]*servers.Server, services map[uuid.UUID]*Service) *placement.Targets {
	nodes := []servers.Server{}
	for _, server := range all {
		if server.IsLiveNode() {
			nodes = append(nodes, *server)
		}
	}
	slices.SortFunc(nodes, func(a, b servers.Server) int { return placement.CompareUUID(a.ID, b.ID) })
	pins := [][2]uuid.UUID{}
	placed := []placement.Placed{}
	for _, svc := range services {
		for _, node := range svc.pins {
			pins = append(pins, [2]uuid.UUID{svc.Named.ID, node})
		}
		placed = append(placed, svc.placed)
	}
	return placement.NewTargets(placement.NewFleet(nodes, pins), placed)
}

// Worlds is the world each reader takes as it is now; the feed swaps in the next.
type Worlds struct {
	current atomic.Pointer[World]
	mu      sync.Mutex
	// Closed, and replaced, with every new world and every Nudge.
	changed chan struct{}
}

// Load reads the world as it is now.
func Load(ctx context.Context, st *store.Store) (*Worlds, error) {
	world, err := read(ctx, st)
	if err != nil {
		return nil, err
	}
	worlds := &Worlds{changed: make(chan struct{})}
	worlds.current.Store(world)
	return worlds, nil
}

// Now is the world as it is now; a world is swapped whole.
func (w *Worlds) Now() *World {
	return w.current.Load()
}

// Changed is closed once desired state may have moved. Take it before reading what it guards,
// and take it again each time it closes: many moves between two looks close it once.
func (w *Worlds) Changed() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.changed
}

// Nudge wakes those waiting on Changed: desired state also reads liveness and volume uploads,
// which live outside the world.
func (w *Worlds) Nudge() {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.changed)
	w.changed = make(chan struct{})
}

func (w *Worlds) set(world *World) {
	w.current.Store(world)
	w.Nudge()
}
