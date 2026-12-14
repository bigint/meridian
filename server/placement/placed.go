package placement

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/store"
)

// Placed is what placement reads of a service.
type Placed struct {
	ID uuid.UUID
	// The deployment that runs, or is going out: the newest deploying, else the newest active.
	Current *uuid.UUID
	// The id of the volume it mounts, if any.
	Volume     *uuid.UUID
	Nodes      []uuid.UUID
	Holding    bool
	HeldVolume *uuid.UUID
	HeldNodes  []uuid.UUID
}

// Targets is the nodes the current deployment runs on; none until there is one.
func (p Placed) Targets(fleet *Fleet) []uuid.UUID {
	if p.Current == nil {
		return nil
	}
	return fleet.Targets(p.ID, p.Nodes, p.Volume != nil)
}

// Held is the nodes the active deployment still runs on while a new one goes out, but for targets.
func (p Placed) Held(fleet *Fleet, targets []uuid.UUID) []uuid.UUID {
	if !p.Holding {
		return nil
	}
	held := fleet.Targets(p.ID, p.HeldNodes, p.HeldVolume != nil)
	return slices.DeleteFunc(held, func(id uuid.UUID) bool {
		return slices.Contains(targets, id)
	})
}

// NeedsPin says whether the service must be pinned to a node again.
func (p Placed) NeedsPin(fleet *Fleet) bool {
	return p.Current != nil &&
		len(fleet.Nodes) > 0 &&
		mustMove(p.Targets(fleet), p.Volume != nil, fleet.dead, len(fleet.alive()) > 0)
}

// mustMove says whether a deployed service must be pinned again: it has no node left, or
// every node it has is dead and a live one could take it. One with a volume stays, as its data is
// on the dead node.
func mustMove(targets []uuid.UUID, withVolume bool, dead map[uuid.UUID]bool, anyAlive bool) bool {
	if len(targets) == 0 {
		return true
	}
	if withVolume || !anyAlive {
		return false
	}
	for _, node := range targets {
		if !dead[node] {
			return false
		}
	}
	return true
}

// LoadPlaced reads the services given, or all of them when only is nil.
func LoadPlaced(ctx context.Context, db store.DB, only []uuid.UUID) ([]Placed, error) {
	rows, err := db.Query(ctx,
		`SELECT s.id, d.id AS current, (d.settings -> 'volume' ->> 'id')::uuid AS volume, d.nodes,
             a.id IS NOT NULL AS holding,
             (a.settings -> 'volume' ->> 'id')::uuid AS held_volume,
             a.nodes AS held_nodes
           FROM services s LEFT JOIN LATERAL (
             SELECT x.id, x.status, x.settings, x.nodes FROM deployments x
             WHERE x.service_id = s.id AND x.status IN ('deploying', 'active')
             ORDER BY CASE x.status WHEN 'deploying' THEN 0 ELSE 1 END, x.id DESC LIMIT 1
           ) d ON true LEFT JOIN LATERAL (
             SELECT x.id, x.settings, x.nodes FROM deployments x
             WHERE x.service_id = s.id AND x.status = 'active' AND d.status = 'deploying'
             ORDER BY x.id DESC LIMIT 1
           ) a ON true
           WHERE ($1::uuid[] IS NULL OR s.id = ANY($1)) ORDER BY s.id`,
		orNull(only),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var placed []Placed
	for rows.Next() {
		var p Placed
		err := rows.Scan(&p.ID, &p.Current, &p.Volume, &p.Nodes, &p.Holding, &p.HeldVolume, &p.HeldNodes)
		if err != nil {
			return nil, err
		}
		placed = append(placed, p)
	}
	return placed, rows.Err()
}
