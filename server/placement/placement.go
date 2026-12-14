// Package placement decides which nodes each service runs on.
package placement

// Place, Repin and SetNodes are the only writers of service_nodes.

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

// Place is the nodes the service runs on, pinning it to one first when it has none it can use.
func Place(ctx context.Context, st *store.Store, serviceID uuid.UUID) ([]uuid.UUID, error) {
	targets, _, _, err := settled(ctx, st.Read(), serviceID)
	if err != nil {
		return nil, err
	}
	if targets != nil {
		return targets, nil
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Read again under the lock: another writer may have pinned it since.
	targets, fleet, svc, err := settled(ctx, tx, serviceID)
	if err != nil {
		return nil, err
	}
	if targets != nil {
		return targets, nil
	}
	presence.Default.OverlayAll(fleet.Nodes)
	node, err := pin(ctx, tx, &fleet, svc, store.Now())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, storeError(err)
	}
	return []uuid.UUID{node}, nil
}

// settled is the service's targets when it needs no pin (never nil then); otherwise nil
// targets, and what was read to choose one.
func settled(ctx context.Context, db store.DB, serviceID uuid.UUID) ([]uuid.UUID, Fleet, Placed, error) {
	fleet, err := loadFleet(ctx, db)
	if err != nil {
		return nil, Fleet{}, Placed{}, storeError(err)
	}
	placed, err := LoadPlaced(ctx, db, []uuid.UUID{serviceID})
	if err != nil {
		return nil, Fleet{}, Placed{}, storeError(err)
	}
	if len(placed) == 0 {
		return nil, Fleet{}, Placed{}, errNoService
	}
	svc := placed[len(placed)-1]
	if len(fleet.Nodes) == 0 {
		return nil, Fleet{}, Placed{}, errNoNode
	}
	if svc.NeedsPin(&fleet) {
		return nil, fleet, svc, nil
	}
	targets := svc.Targets(&fleet)
	if targets == nil {
		targets = []uuid.UUID{}
	}
	return targets, fleet, svc, nil
}

// Repin pins again the services with no node left, or whose every node is dead.
func Repin(ctx context.Context, st *store.Store, now time.Time, started presence.Started) (int64, error) {
	fleet, err := loadFleet(ctx, st.Read())
	if err != nil {
		return 0, storeError(err)
	}
	presence.Default.OverlayAll(fleet.Nodes)
	fleet.markDead(now, started)
	placed, err := LoadPlaced(ctx, st.Read(), nil)
	if err != nil {
		return 0, storeError(err)
	}
	needed := slices.ContainsFunc(placed, func(s Placed) bool { return s.NeedsPin(&fleet) })
	if !needed {
		return 0, nil
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return 0, storeError(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	moved, err := repinTx(ctx, tx, presence.Default, now, started)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, storeError(err)
	}
	return moved, nil
}

func repinTx(ctx context.Context, db store.DB, p *presence.Presence, now time.Time, started presence.Started) (int64, error) {
	fleet, err := loadFleet(ctx, db)
	if err != nil {
		return 0, storeError(err)
	}
	p.OverlayAll(fleet.Nodes)
	fleet.markDead(now, started)
	placed, err := LoadPlaced(ctx, db, nil)
	if err != nil {
		return 0, storeError(err)
	}
	var moved int64
	for _, svc := range placed {
		if !svc.NeedsPin(&fleet) {
			continue
		}
		to, err := pin(ctx, db, &fleet, svc, now)
		if err != nil {
			return 0, err
		}
		slog.Info("placement: moved a service off nodes that are gone", "service_id", svc.ID, "server_id", to)
		moved++
	}
	return moved, nil
}

// pin: a volume's data stays on the old node; it starts empty on the new one.
func pin(ctx context.Context, db store.DB, fleet *Fleet, svc Placed, now time.Time) (uuid.UUID, error) {
	// Of equals, the lowest id.
	best := -1
	var bestKey [3]int64
	for i, n := range fleet.Nodes {
		key := [3]int64{
			flag(!fleet.dead[n.ID]),
			flag(!presence.Stale(n, now)),
			0,
		}
		if n.MemoryFree != nil {
			key[2] = *n.MemoryFree
		}
		if best < 0 || greater(key, bestKey) {
			best = i
			bestKey = key
		}
	}
	if best < 0 {
		return uuid.UUID{}, errNoNode
	}
	node := fleet.Nodes[best].ID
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

func greater(a, b [3]int64) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// SetNodes pins the service to the nodes given that are not deleted; none leaves the pins as they are.
func SetNodes(ctx context.Context, db store.DB, service uuid.UUID, nodes []uuid.UUID) error {
	if nodes == nil {
		nodes = []uuid.UUID{}
	}
	rows, err := db.Query(ctx,
		"SELECT id FROM servers WHERE id = ANY($1) AND deleted_at IS NULL ORDER BY id",
		nodes,
	)
	if err != nil {
		return err
	}
	kept, err := ScanIDs(rows)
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

// Named is the nodes a service runs on, in id order.
func Named(ctx context.Context, db store.DB, service uuid.UUID) ([]uuid.UUID, error) {
	rows, err := db.Query(ctx,
		"SELECT server_id FROM service_nodes WHERE service_id = $1 ORDER BY server_id",
		service,
	)
	if err != nil {
		return nil, err
	}
	return ScanIDs(rows)
}

// ScanIDs reads a column of ids, never nil.
func ScanIDs(rows pgx.Rows) ([]uuid.UUID, error) {
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
