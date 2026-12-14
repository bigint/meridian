package placement

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/servers"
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

// targets is the nodes the current deployment runs on; none until there is one.
func (p Placed) targets(fleet *Fleet) []uuid.UUID {
	if p.Current == nil {
		return nil
	}
	return fleet.Targets(p.ID, p.Nodes, p.Volume != nil)
}

// held is the nodes the active deployment still runs on while a new one goes out, but for targets.
func (p Placed) held(fleet *Fleet, targets []uuid.UUID) []uuid.UUID {
	if !p.Holding {
		return nil
	}
	held := fleet.Targets(p.ID, p.HeldNodes, p.HeldVolume != nil)
	return slices.DeleteFunc(held, func(id uuid.UUID) bool {
		return slices.Contains(targets, id)
	})
}

// needsPin says whether a deployed service must be pinned again: it has no node left, or
// every node it has is dead and a live one could take it. One with a volume stays, as its data is
// on the dead node.
func (p Placed) needsPin(fleet *Fleet) bool {
	if p.Current == nil || len(fleet.Nodes) == 0 {
		return false
	}
	targets := p.targets(fleet)
	if len(targets) == 0 {
		return true
	}
	alive := func(n servers.Server) bool { return !fleet.dead[n.ID] }
	if p.Volume != nil || !slices.ContainsFunc(fleet.Nodes, alive) {
		return false
	}
	return !slices.ContainsFunc(targets, func(id uuid.UUID) bool { return !fleet.dead[id] })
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
		only,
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
