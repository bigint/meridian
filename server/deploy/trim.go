package deploy

// Old rows stay while active, on a node, holding an image in a builder's registry that is still
// there, or the newest with a volume.

import (
	"context"

	"github.com/bigint/meridian/server/store"
)

const (
	trimKeep  int64 = 100
	trimBatch int64 = 500
)

// Trim deletes old deployments in batches and says how many went.
func Trim(ctx context.Context, st *store.Store) (int64, error) {
	var trimmed int64
	for {
		gone, err := trimOnce(ctx, st)
		if err != nil {
			return trimmed, err
		}
		trimmed += gone
		if gone < trimBatch {
			return trimmed, nil
		}
	}
}

func trimOnce(ctx context.Context, st *store.Store) (int64, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	done, err := tx.Exec(ctx,
		`DELETE FROM deployments WHERE id IN (
           SELECT d.id FROM (
             SELECT id, service_id, status, builder_id, image_pruned_at,
                    settings -> 'volume' ->> 'path' IS NOT NULL AS volume,
                    row_number() OVER (PARTITION BY service_id ORDER BY id DESC) AS n
               FROM deployments
           ) d
           WHERE d.n > $1
             AND d.status IN ('failed', 'cancelled', 'removed')
             AND (d.builder_id IS NULL OR d.image_pruned_at IS NOT NULL OR EXISTS (
               SELECT 1 FROM servers b WHERE b.id = d.builder_id AND b.deleted_at IS NOT NULL))
             AND NOT EXISTS (SELECT 1 FROM placements p WHERE p.deployment_id = d.id)
             AND NOT EXISTS (SELECT 1 FROM unit_reports u WHERE u.deployment_id = d.id)
             AND NOT (d.volume AND NOT EXISTS (
               SELECT 1 FROM deployments v
                WHERE v.service_id = d.service_id AND v.id > d.id
                  AND v.settings -> 'volume' ->> 'path' IS NOT NULL))
           ORDER BY d.id LIMIT $2
         )`,
		trimKeep, trimBatch)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return done.RowsAffected(), nil
}
