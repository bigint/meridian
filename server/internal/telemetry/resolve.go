package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	resolveTTL   = 60 * time.Second
	resolveLimit = 10000
)

type resolved struct {
	project, service int64
	until            time.Time
}

// Resolver finds the project a service belongs to, and the service and
// project of a deployment, from the store, remembering each answer for a
// minute.
type Resolver struct {
	st  *store.Store
	now func() time.Time

	mu          sync.Mutex
	services    map[int64]resolved
	deployments map[int64]resolved
}

// NewResolver returns a resolver reading from st.
func NewResolver(st *store.Store) *Resolver {
	return &Resolver{st: st, now: time.Now, services: map[int64]resolved{}, deployments: map[int64]resolved{}}
}

func (r *Resolver) get(m map[int64]resolved, id int64) (resolved, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := m[id]
	return e, ok && r.now().Before(e.until)
}

func (r *Resolver) put(m map[int64]resolved, id int64, e resolved) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(m) >= resolveLimit {
		now := r.now()
		for k, v := range m {
			if !now.Before(v.until) {
				delete(m, k)
			}
		}
		if len(m) >= resolveLimit {
			clear(m)
		}
	}
	e.until = r.now().Add(resolveTTL)
	m[id] = e
}

// Project is the project a service belongs to; 0 when there is no such
// service.
func (r *Resolver) Project(ctx context.Context, service int64) (int64, error) {
	if service <= 0 {
		return 0, nil
	}
	if e, ok := r.get(r.services, service); ok {
		return e.project, nil
	}
	row, err := db.New(r.st.ReadDB()).GetService(ctx, service)
	if errors.Is(err, sql.ErrNoRows) {
		r.put(r.services, service, resolved{})
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	r.put(r.services, service, resolved{project: row.ProjectID})
	return row.ProjectID, nil
}

// Deployment is the project and service a deployment belongs to; zeros when
// there is no such deployment.
func (r *Resolver) Deployment(ctx context.Context, id int64) (project, service int64, err error) {
	if id <= 0 {
		return 0, 0, nil
	}
	if e, ok := r.get(r.deployments, id); ok {
		return e.project, e.service, nil
	}
	d, err := db.New(r.st.ReadDB()).GetDeployment(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		r.put(r.deployments, id, resolved{})
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	project, err = r.Project(ctx, d.ServiceID)
	if err != nil {
		return 0, 0, err
	}
	r.put(r.deployments, id, resolved{project: project, service: d.ServiceID})
	return project, d.ServiceID, nil
}
