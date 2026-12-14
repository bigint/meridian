// Package placement decides which nodes each service runs on.
package placement

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

var (
	errNoNode    = errors.New("placement: there is no node to run the service on; add one from Servers")
	errNoService = errors.New("placement: no such service")
)

func storeError(err error) error {
	return fmt.Errorf("placement: %w", err)
}

// CompareUUID orders ids by their bytes.
func CompareUUID(a, b uuid.UUID) int {
	return bytes.Compare(a[:], b[:])
}

// Place pins the service to a node when it has none it can use.
func Place(ctx context.Context, st *store.Store, serviceID uuid.UUID) error {
	needsPin, _, _, err := settled(ctx, st.Read(), serviceID)
	if err != nil {
		return err
	}
	if !needsPin {
		return nil
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return storeError(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Read again under the lock: another writer may have pinned it since.
	needsPin, fleet, svc, err := settled(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	if !needsPin {
		return nil
	}
	presence.Default.OverlayAll(fleet.Nodes)
	if _, err := pin(ctx, tx, &fleet, svc, store.Now()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError(err)
	}
	return nil
}

// settled is whether the service needs a pin, and what was read to choose one.
func settled(ctx context.Context, db store.DB, serviceID uuid.UUID) (bool, Fleet, Placed, error) {
	fleet, err := loadFleet(ctx, db)
	if err != nil {
		return false, Fleet{}, Placed{}, storeError(err)
	}
	placed, err := LoadPlaced(ctx, db, []uuid.UUID{serviceID})
	if err != nil {
		return false, Fleet{}, Placed{}, storeError(err)
	}
	if len(placed) == 0 {
		return false, Fleet{}, Placed{}, errNoService
	}
	svc := placed[len(placed)-1]
	if len(fleet.Nodes) == 0 {
		return false, Fleet{}, Placed{}, errNoNode
	}
	return svc.needsPin(&fleet), fleet, svc, nil
}

// Repin pins again the services with no node left, or whose every node is dead; true when it
// pinned one.
func Repin(ctx context.Context, st *store.Store, now time.Time, started presence.Started) (bool, error) {
	fleet, placed, err := judged(ctx, st.Read(), now, started)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(placed, func(s Placed) bool { return s.needsPin(&fleet) }) {
		return false, nil
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return false, storeError(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Read again under the lock: another writer may have pinned them since.
	fleet, placed, err = judged(ctx, tx, now, started)
	if err != nil {
		return false, err
	}
	moved := false
	for _, svc := range placed {
		if !svc.needsPin(&fleet) {
			continue
		}
		to, err := pin(ctx, tx, &fleet, svc, now)
		if err != nil {
			return false, err
		}
		slog.Info("placement: moved a service off nodes that are gone", "service_id", svc.ID, "server_id", to)
		moved = true
	}
	if err := tx.Commit(ctx); err != nil {
		return false, storeError(err)
	}
	return moved, nil
}

// judged is the fleet with its dead nodes marked, and every service as placement reads it.
func judged(ctx context.Context, db store.DB, now time.Time, started presence.Started) (Fleet, []Placed, error) {
	fleet, err := loadFleet(ctx, db)
	if err != nil {
		return Fleet{}, nil, storeError(err)
	}
	presence.Default.OverlayAll(fleet.Nodes)
	fleet.markDead(now, started)
	placed, err := LoadPlaced(ctx, db, nil)
	if err != nil {
		return Fleet{}, nil, storeError(err)
	}
	return fleet, placed, nil
}

// pin: a volume's data stays on the old node; it starts empty on the new one. The fleet has
// a node.
func pin(ctx context.Context, db store.DB, fleet *Fleet, svc Placed, now time.Time) (uuid.UUID, error) {
	key := func(n servers.Server) [3]int64 {
		var free int64
		if n.MemoryFree != nil {
			free = *n.MemoryFree
		}
		return [3]int64{flag(!fleet.dead[n.ID]), flag(!presence.Stale(n, now)), free}
	}
	// Of equals, the lowest id.
	node := slices.MaxFunc(fleet.Nodes, func(a, b servers.Server) int {
		ka, kb := key(a), key(b)
		return slices.Compare(ka[:], kb[:])
	}).ID
	if _, err := db.Exec(ctx, "DELETE FROM service_nodes WHERE service_id = $1", svc.ID); err != nil {
		return uuid.UUID{}, storeError(err)
	}
	if _, err := db.Exec(ctx,
		"INSERT INTO service_nodes (service_id, server_id) VALUES ($1, $2)",
		svc.ID, node,
	); err != nil {
		return uuid.UUID{}, storeError(err)
	}
	if _, err := db.Exec(ctx,
		`UPDATE deployments SET nodes = ARRAY[$2]::uuid[]
         WHERE service_id = $1 AND status IN ('deploying', 'active')
           AND (nodes IS NULL OR NOT nodes && $3)`,
		svc.ID, node, fleet.liveIDs(),
	); err != nil {
		return uuid.UUID{}, storeError(err)
	}
	return node, nil
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// SetNodes pins the service to the nodes given that are not deleted; none leaves the pins as they are.
func SetNodes(ctx context.Context, db store.DB, service uuid.UUID, nodes []uuid.UUID) error {
	rows, err := db.Query(ctx,
		"SELECT id FROM servers WHERE id = ANY($1) AND deleted_at IS NULL ORDER BY id",
		nodes,
	)
	if err != nil {
		return err
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if len(kept) == 0 {
		return nil
	}
	named, err := Named(ctx, db, service)
	if err != nil {
		return err
	}
	if slices.Equal(kept, named) {
		return nil
	}
	if _, err := db.Exec(ctx, "DELETE FROM service_nodes WHERE service_id = $1", service); err != nil {
		return err
	}
	_, err = db.Exec(ctx,
		"INSERT INTO service_nodes (service_id, server_id) SELECT $1, unnest($2::uuid[])",
		service, kept,
	)
	return err
}

// Named is the nodes the service is pinned to, in id order.
func Named(ctx context.Context, db store.DB, service uuid.UUID) ([]uuid.UUID, error) {
	rows, err := db.Query(ctx,
		"SELECT server_id FROM service_nodes WHERE service_id = $1 ORDER BY server_id",
		service,
	)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
