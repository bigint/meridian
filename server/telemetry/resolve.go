package telemetry

// Answers are cached a minute: every telemetry row names one, and they rarely change.

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/store"
)

const ttl = time.Minute

// cached is an answer and when it lapses.
type cached[T any] struct {
	value T
	until time.Time
}

// runKey is a server and a service.
type runKey struct {
	server  uuid.UUID
	service uuid.UUID
}

// resolver answers what telemetry rows name: a deployment's service, and whether a service
// ran on a server.
type resolver struct {
	deploymentsMu sync.Mutex
	deployments   map[uuid.UUID]cached[uuid.UUID]
	runsMu        sync.Mutex
	runs          map[runKey]cached[bool]
}

func newResolver() *resolver {
	return &resolver{
		deployments: map[uuid.UUID]cached[uuid.UUID]{},
		runs:        map[runKey]cached[bool]{},
	}
}

// Deployment is the deployment's service; uuid.Nil when there's no such deployment.
func (r *resolver) Deployment(ctx context.Context, st *store.Store, id uuid.UUID) (uuid.UUID, error) {
	r.deploymentsMu.Lock()
	entry, ok := r.deployments[id]
	r.deploymentsMu.Unlock()
	if ok && time.Now().Before(entry.until) {
		return entry.value, nil
	}
	var service uuid.UUID
	err := st.Read().QueryRow(ctx, "SELECT service_id FROM deployments WHERE id = $1", id).Scan(&service)
	if errors.Is(err, pgx.ErrNoRows) {
		service = uuid.Nil
	} else if err != nil {
		return uuid.Nil, err
	}
	now := time.Now()
	r.deploymentsMu.Lock()
	defer r.deploymentsMu.Unlock()
	// Lapsed answers go as new ones come, so the map holds only live ones.
	for key, entry := range r.deployments {
		if !now.Before(entry.until) {
			delete(r.deployments, key)
		}
	}
	r.deployments[id] = cached[uuid.UUID]{value: service, until: now.Add(ttl)}
	return service, nil
}

// RunsOn says whether service has run on server.
func (r *resolver) RunsOn(ctx context.Context, st *store.Store, server uuid.UUID, service uuid.UUID) (bool, error) {
	key := runKey{server: server, service: service}
	r.runsMu.Lock()
	entry, ok := r.runs[key]
	r.runsMu.Unlock()
	if ok && time.Now().Before(entry.until) {
		return entry.value, nil
	}
	ran, err := placement.RanOn(ctx, st.Read(), server, []uuid.UUID{service})
	if err != nil {
		return false, err
	}
	_, runs := ran[service]
	now := time.Now()
	r.runsMu.Lock()
	defer r.runsMu.Unlock()
	for key, entry := range r.runs {
		if !now.Before(entry.until) {
			delete(r.runs, key)
		}
	}
	r.runs[key] = cached[bool]{value: runs, until: now.Add(ttl)}
	return runs, nil
}
