package history

// A removed deployment went live when the one before it was first replaced after it started building.

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const maxDeploys = 200

type row struct {
	ID         uuid.UUID
	Status     string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt time.Time
}

type live struct {
	ID       uuid.UUID
	Active   bool
	Began    int64
	Finished int64
}

// deploys is only for a service: a scope of many services can see more deploys than a
// chart can mark.
func deploys(ctx context.Context, st *store.Store, scope Scope, from int64, to int64) ([]model.DeployMarker, error) {
	if scope.Kind != model.ScopeService {
		return []model.DeployMarker{}, nil
	}
	rows, err := st.Read().Query(ctx,
		`SELECT id, status, created_at, started_at, finished_at
           FROM deployments
           WHERE status IN ('active', 'removed') AND finished_at >= to_timestamp($1::bigint)
             AND service_id = $2
           ORDER BY id DESC LIMIT 2000`,
		from, scope.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lives []live
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ID, &r.Status, &r.CreatedAt, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		began := r.CreatedAt
		if r.StartedAt != nil {
			began = *r.StartedAt
		}
		lives = append(lives, live{
			ID:       r.ID,
			Active:   r.Status == "active",
			Began:    began.Unix(),
			Finished: r.FinishedAt.Unix(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var removed []live
	for _, r := range lives {
		if !r.Active {
			removed = append(removed, r)
		}
	}
	out := []model.DeployMarker{}
	for _, r := range lives {
		at, ok := r.Finished, r.Active
		if !r.Active {
			for _, p := range removed {
				if bytes.Compare(p.ID[:], r.ID[:]) < 0 && p.Finished >= r.Began && (!ok || p.Finished < at) {
					at, ok = p.Finished, true
				}
			}
		}
		if !ok || at < from || at >= to {
			continue
		}
		out = append(out, model.DeployMarker{At: at, DeploymentID: r.ID})
	}
	slices.SortStableFunc(out, func(a, b model.DeployMarker) int {
		return cmp.Compare(a.At, b.At)
	})
	if len(out) > maxDeploys {
		out = out[len(out)-maxDeploys:]
	}
	return out, nil
}
