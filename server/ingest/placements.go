package ingest

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/store"
)

// shown is the columns pages show, compared to decide which rows a snapshot changes.
type shown struct {
	Name         string
	Kind         proto.ContainerKind
	Service      *string
	Image        *string
	Version      *string
	State        *string
	Health       *string
	ServiceID    *uuid.UUID
	DeploymentID *uuid.UUID
	StartedAt    *int64
}

func (s shown) equal(o shown) bool {
	return s.Name == o.Name && s.Kind == o.Kind &&
		same(s.Service, o.Service) && same(s.Image, o.Image) &&
		same(s.Version, o.Version) && same(s.State, o.State) &&
		same(s.Health, o.Health) && same(s.ServiceID, o.ServiceID) &&
		same(s.DeploymentID, o.DeploymentID) && same(s.StartedAt, o.StartedAt)
}

func same[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// plan is what a snapshot changes in a server's placements.
type plan struct {
	upserts []upsert
	gone    []string
}

type upsert struct {
	container container
	serviceID *uuid.UUID
}

func (p plan) empty() bool {
	return len(p.upserts) == 0 && len(p.gone) == 0
}

// placementsDiffer only reads, so a snapshot that changes nothing needs no writer.
func placementsDiffer(ctx context.Context, db store.DB, snap snapshot, server uuid.UUID) (bool, error) {
	p, err := newPlan(ctx, db, snap, server)
	if err != nil {
		return false, err
	}
	return !p.empty(), nil
}

// recordPlacements writes what the snapshot changes, and removes the ones it no longer has.
func recordPlacements(ctx context.Context, db store.DB, snap snapshot, server uuid.UUID) (bool, error) {
	p, err := newPlan(ctx, db, snap, server)
	if err != nil {
		return false, err
	}
	for _, u := range p.upserts {
		if err := upsertPlacement(ctx, db, server, u.container, u.serviceID); err != nil {
			return false, err
		}
	}
	for _, gone := range p.gone {
		_, err := db.Exec(ctx,
			"DELETE FROM placements WHERE server_id = $1 AND container_id = $2",
			server, gone,
		)
		if err != nil {
			return false, err
		}
	}
	return !p.empty(), nil
}

// newPlan compares the snapshot's containers with the server's placements as stored.
func newPlan(ctx context.Context, db store.DB, snap snapshot, server uuid.UUID) (plan, error) {
	services, err := serviceIDs(ctx, db, snap, server)
	if err != nil {
		return plan{}, err
	}
	before, err := stored(ctx, db, server)
	if err != nil {
		return plan{}, err
	}

	var p plan
	seen := map[string]bool{}
	for _, container := range snap.Containers {
		if container.ID == "" || seen[container.ID] {
			continue
		}
		seen[container.ID] = true
		var serviceID *uuid.UUID
		if container.Service != nil && container.Kind == proto.ContainerKindApp {
			if id, ok := services[*container.Service]; ok {
				serviceID = &id
			}
		}
		next := shown{
			Name:         container.Name,
			Kind:         container.Kind,
			Service:      container.Service,
			Image:        image(container.Image),
			Version:      container.Version,
			State:        container.State,
			Health:       container.Health,
			ServiceID:    serviceID,
			DeploymentID: container.Deployment,
			StartedAt:    unix(container.StartedAt),
		}
		if shown, ok := before[container.ID]; !ok || !shown.equal(next) {
			p.upserts = append(p.upserts, upsert{container: container, serviceID: serviceID})
		}
	}
	for id := range before {
		if !seen[id] {
			p.gone = append(p.gone, id)
		}
	}
	return p, nil
}

// stored is the server's placements as stored, by container id.
func stored(ctx context.Context, db store.DB, server uuid.UUID) (map[string]shown, error) {
	rows, err := db.Query(ctx,
		`SELECT container_id, name, kind, service_id, service, image, version, state,
           health, started_at, deployment_id
         FROM placements WHERE server_id = $1`,
		server,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	before := map[string]shown{}
	for rows.Next() {
		var id, kind string
		var shown shown
		var startedAt *time.Time
		err := rows.Scan(&id, &shown.Name, &kind, &shown.ServiceID, &shown.Service, &shown.Image,
			&shown.Version, &shown.State, &shown.Health, &startedAt, &shown.DeploymentID)
		if err != nil {
			return nil, err
		}
		shown.Kind, err = proto.ParseContainerKind(kind)
		if err != nil {
			return nil, err
		}
		shown.StartedAt = unix(startedAt)
		before[id] = shown
	}
	return before, rows.Err()
}

func image(image string) *string {
	if image == "" {
		return nil
	}
	return &image
}

func unix(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	seconds := t.Unix()
	return &seconds
}

func upsertPlacement(ctx context.Context, db store.DB, server uuid.UUID, container container, serviceID *uuid.UUID) error {
	// Whole seconds, as the comparison in newPlan reads them.
	var startedAt *time.Time
	if container.StartedAt != nil {
		whole := time.Unix(container.StartedAt.Unix(), 0).In(container.StartedAt.Location())
		startedAt = &whole
	}
	_, err := db.Exec(ctx,
		`INSERT INTO placements (server_id, container_id, name, kind, service_id, service,
           image, version, state, health, started_at, deployment_id)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
         ON CONFLICT (server_id, container_id) DO UPDATE SET
           name = excluded.name, kind = excluded.kind, service_id = excluded.service_id,
           service = excluded.service, image = excluded.image,
           version = excluded.version, state = excluded.state, health = excluded.health,
           started_at = excluded.started_at, deployment_id = excluded.deployment_id`,
		server, container.ID, container.Name, container.Kind.String(), serviceID, container.Service,
		image(container.Image), container.Version, container.State, container.Health,
		startedAt, container.Deployment,
	)
	return err
}

// serviceIDs: the label is the node's word only; a container claiming a service placed
// elsewhere gets no service.
func serviceIDs(ctx context.Context, db store.DB, snap snapshot, server uuid.UUID) (map[string]uuid.UUID, error) {
	named := map[string]uuid.UUID{}
	for _, container := range snap.Containers {
		if container.Kind != proto.ContainerKindApp || container.Service == nil {
			continue
		}
		if id, ok := proto.ServiceOfApp(*container.Service); ok {
			named[*container.Service] = id
		}
	}
	if len(named) == 0 {
		return named, nil
	}
	ids := make([]uuid.UUID, 0, len(named))
	for _, id := range named {
		ids = append(ids, id)
	}
	rows, err := db.Query(ctx, "SELECT id FROM services WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	existing, err := placement.ScanIDs(rows)
	if err != nil {
		return nil, err
	}
	ran, err := placement.RanOn(ctx, db, server, existing)
	if err != nil {
		return nil, err
	}
	for service, id := range named {
		if !ran[id] {
			delete(named, service)
		}
	}
	return named, nil
}
