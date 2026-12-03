// Package placement decides which node runs a service.
package placement

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// ErrNoNode is Place's answer when no live node can take the service.
var ErrNoNode = errors.New("placement: there is no node to run the service on; add one from Settings → Servers")

// Place returns the node that runs the service. It keeps the service where
// it is while that server is live, not deleted and still a node. Otherwise
// it picks the live node with the most free memory at its last snapshot (a
// node that never said counts as none free; ties go to the lowest id)
// and stores it.
func Place(ctx context.Context, st *store.Store, serviceID int64) (int64, error) {
	var placed int64
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, serviceID)
		if err != nil {
			return err
		}
		if svc.ServerID.Valid {
			srv, err := q.GetServer(ctx, svc.ServerID.Int64)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && !srv.DeletedAt.Valid && srv.NodeIndex.Valid {
				placed = srv.ID
				return nil
			}
		}
		nodes, err := q.ListLiveNodes(ctx)
		if err != nil {
			return err
		}
		var best *db.Server
		for i := range nodes {
			n := &nodes[i]
			if best == nil || n.MemoryFree.Int64 > best.MemoryFree.Int64 {
				best = n
			}
		}
		if best == nil {
			return ErrNoNode
		}
		placed = best.ID
		return q.PlaceService(ctx, db.PlaceServiceParams{
			ServerID:  sql.NullInt64{Int64: best.ID, Valid: true},
			UpdatedAt: store.Time{Time: time.Now().UTC()}, ID: svc.ID,
		})
	})
	return placed, err
}
