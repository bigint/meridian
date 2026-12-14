package placement

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/store"
)

// Targets is where every service runs, and what it still holds or moves, on the fleet.
type Targets struct {
	Fleet      Fleet
	byService  map[uuid.UUID][]uuid.UUID
	held       map[uuid.UUID][]uuid.UUID
	withVolume map[uuid.UUID]bool
	// By service.
	moves map[uuid.UUID]Move
}

// Move is a volume going with its service from the node that held it.
type Move struct {
	Deployment uuid.UUID
	From       uuid.UUID
	Volume     uuid.UUID
}

// LoadTargets reads every service's targets.
func LoadTargets(ctx context.Context, db store.DB) (*Targets, error) {
	return loadTargets(ctx, db, nil)
}

// LoadServiceTargets reads the targets of the services given.
func LoadServiceTargets(ctx context.Context, db store.DB, services []uuid.UUID) (*Targets, error) {
	if services == nil {
		services = []uuid.UUID{}
	}
	return loadTargets(ctx, db, services)
}

func loadTargets(ctx context.Context, db store.DB, only []uuid.UUID) (*Targets, error) {
	fleet, err := loadFleet(ctx, db)
	if err != nil {
		return nil, err
	}
	placed, err := LoadPlaced(ctx, db, only)
	if err != nil {
		return nil, err
	}
	return NewTargets(fleet, placed), nil
}

// NewTargets places the services on the fleet.
func NewTargets(fleet Fleet, placed []Placed) *Targets {
	t := &Targets{
		Fleet:      fleet,
		byService:  map[uuid.UUID][]uuid.UUID{},
		held:       map[uuid.UUID][]uuid.UUID{},
		withVolume: map[uuid.UUID]bool{},
		moves:      map[uuid.UUID]Move{},
	}
	for _, s := range placed {
		if s.Volume != nil {
			t.withVolume[s.ID] = true
		}
		targets := s.Targets(&t.Fleet)
		on := s.Held(&t.Fleet, targets)
		// Only the same volume moves; a new one starts empty where it lands.
		if s.Current != nil && len(on) > 0 && s.Volume != nil &&
			s.HeldVolume != nil && *s.HeldVolume == *s.Volume {
			t.moves[s.ID] = Move{
				Deployment: *s.Current,
				From:       on[0],
				Volume:     *s.Volume,
			}
		}
		if len(on) > 0 {
			t.held[s.ID] = on
		}
		t.byService[s.ID] = targets
	}
	return t
}

// Of is the nodes the service runs on.
func (t *Targets) Of(service uuid.UUID) []uuid.UUID {
	return t.byService[service]
}

// HasVolume says whether the service mounts a volume.
func (t *Targets) HasVolume(service uuid.UUID) bool {
	return t.withVolume[service]
}

// Moving is the move of the service's volume, if one moves.
func (t *Targets) Moving(service uuid.UUID) (Move, bool) {
	m, ok := t.moves[service]
	return m, ok
}

// MoveOf is the service and the move a deployment makes, if it moves a volume.
func (t *Targets) MoveOf(deployment uuid.UUID) (uuid.UUID, Move, bool) {
	for service, m := range t.moves {
		if m.Deployment == deployment {
			return service, m, true
		}
	}
	return uuid.UUID{}, Move{}, false
}

// ServiceMove is a service and the move of its volume.
type ServiceMove struct {
	Service uuid.UUID
	Move    Move
}

// MovingFrom is the moves off the node, by service.
func (t *Targets) MovingFrom(node uuid.UUID) []ServiceMove {
	var out []ServiceMove
	for service, m := range t.moves {
		if m.From == node {
			out = append(out, ServiceMove{Service: service, Move: m})
		}
	}
	slices.SortFunc(out, func(a, b ServiceMove) int {
		return CompareUUID(a.Service, b.Service)
	})
	return out
}

// Runs says whether the service runs on the node.
func (t *Targets) Runs(service uuid.UUID, node uuid.UUID) bool {
	return slices.Contains(t.Of(service), node)
}

// Holds says whether the node still holds the service while it goes out elsewhere.
func (t *Targets) Holds(service uuid.UUID, node uuid.UUID) bool {
	return slices.Contains(t.held[service], node)
}

// HeldOn is the services the node still holds, in id order.
func (t *Targets) HeldOn(node uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for service, nodes := range t.held {
		if slices.Contains(nodes, node) {
			out = append(out, service)
		}
	}
	slices.SortFunc(out, CompareUUID)
	return out
}

// On is the services the node runs, in id order.
func (t *Targets) On(node uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for service, nodes := range t.byService {
		if slices.Contains(nodes, node) {
			out = append(out, service)
		}
	}
	slices.SortFunc(out, CompareUUID)
	return out
}

// Pairs is every (service, node), in no order.
func (t *Targets) Pairs() [][2]uuid.UUID {
	var out [][2]uuid.UUID
	for service, nodes := range t.byService {
		for _, node := range nodes {
			out = append(out, [2]uuid.UUID{service, node})
		}
	}
	return out
}
