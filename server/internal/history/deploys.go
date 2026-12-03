package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// maxDeploys is the most deploy markers a range shows, the newest.
const maxDeploys = 200

// Deploy is a deployment of the scope going live.
type Deploy struct {
	At                      time.Time
	DeploymentID, ServiceID int64
	Label                   string // "api #42"
}

// deploys are the deployments of the scope that went live in [from, to).
//
// Deployments don't keep when they went live once they are replaced: an
// active one's finished_at is that moment, and a removed one's is when it was
// replaced. So a removed deployment went live when the deployment before it
// was replaced: the first removal of an older deployment of the service
// after it started building. One that never went live has none, or shows
// with the deployment that replaced it.
func deploys(ctx context.Context, st *store.Store, scope string, id int64, from, to time.Time) ([]Deploy, error) {
	q := db.New(st.ReadDB())
	arg := db.ListLiveDeploymentsSinceParams{Since: store.NullTime{Time: store.Time{Time: from}, Valid: true}}
	only := int64(0)
	switch scope {
	case ScopeServer:
		arg.ServerID = id
	case ScopeProject:
		arg.ProjectID = id
	case ScopeService:
		arg.ServiceID = id
	case ScopeDeployment:
		// Its service's, to find when it went live.
		d, err := q.GetDeployment(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return []Deploy{}, nil
		} else if err != nil {
			return nil, err
		}
		arg.ServiceID, only = d.ServiceID, id
	}
	rows, err := q.ListLiveDeploymentsSince(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	removed := map[int64][]db.ListLiveDeploymentsSinceRow{} // by service
	for _, r := range rows {
		if r.Status == "removed" {
			removed[r.ServiceID] = append(removed[r.ServiceID], r)
		}
	}
	out := []Deploy{}
	for _, r := range rows {
		if only != 0 && r.ID != only {
			continue
		}
		var at time.Time
		if r.Status == "active" {
			at = r.FinishedAt.Time.Time
		} else {
			began := r.CreatedAt.Time
			if r.StartedAt.Valid {
				began = r.StartedAt.Time.Time
			}
			for _, p := range removed[r.ServiceID] {
				if p.ID < r.ID && !p.FinishedAt.Time.Before(began) && (at.IsZero() || p.FinishedAt.Time.Before(at)) {
					at = p.FinishedAt.Time.Time
				}
			}
		}
		if at.IsZero() || at.Before(from) || !at.Before(to) {
			continue
		}
		out = append(out, Deploy{At: at.UTC(), DeploymentID: r.ID, ServiceID: r.ServiceID, Label: fmt.Sprintf("%s #%d", r.ServiceName, r.ID)})
	}
	slices.SortFunc(out, func(a, b Deploy) int { return a.At.Compare(b.At) })
	if len(out) > maxDeploys {
		out = out[len(out)-maxDeploys:]
	}
	return out, nil
}
