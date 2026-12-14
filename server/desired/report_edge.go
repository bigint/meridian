package desired

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// noteEdge keeps what an edge found probing others, and whether the node holds units but runs
// none. It is true when that hold changed, which moves the DNS answers.
func noteEdge(ctx context.Context, st *store.Store, server servers.Server, report proto.Report, now time.Time) (bool, error) {
	held := report.Serves != nil && !*report.Serves
	heldChanged := report.Serves != nil && held != server.Held
	if len(report.Probes) == 0 && !heldChanged {
		return false, nil
	}
	tx, err := st.WriteIn(ctx, store.ScopeServer(server.ID))
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if len(report.Probes) > 0 {
		targets := make([]uuid.UUID, 0, len(report.Probes))
		oks := make([]bool, 0, len(report.Probes))
		seen := map[uuid.UUID]bool{}
		for _, p := range report.Probes {
			if p.Target == server.ID || seen[p.Target] {
				continue
			}
			seen[p.Target] = true
			targets = append(targets, p.Target)
			oks = append(oks, p.OK)
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO edge_probes (prober, target, failures, ok_at, reported_at)
             SELECT $1, p.target, CASE WHEN p.ok THEN 0 ELSE 1 END,
                    CASE WHEN p.ok THEN $4::timestamptz END, $4
               FROM unnest($2::uuid[], $3::bool[]) AS p(target, ok)
               JOIN servers s ON s.id = p.target AND s.deleted_at IS NULL
             ON CONFLICT (prober, target) DO UPDATE SET
               failures = CASE WHEN excluded.failures = 0 THEN 0 ELSE edge_probes.failures + 1 END,
               ok_at = COALESCE(excluded.ok_at, edge_probes.ok_at),
               reported_at = excluded.reported_at`,
			server.ID, targets, oks, now)
		if err != nil {
			return false, err
		}
	}
	if heldChanged {
		_, err = tx.Exec(ctx, "UPDATE servers SET held = $1 WHERE id = $2", held, server.ID)
		if err != nil {
			return false, err
		}
	}
	return heldChanged, tx.Commit(ctx)
}
