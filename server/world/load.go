package world

import (
	"context"
	"maps"
	"slices"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// changed is what a run of changes names, by topic.
type changed struct {
	servers  map[uuid.UUID]struct{}
	services map[uuid.UUID]struct{}
	// Servers whose unit reports changed.
	units map[uuid.UUID]struct{}
	// The edge settings, probes or certificates.
	edge bool
}

func newChanged() changed {
	return changed{
		servers:  map[uuid.UUID]struct{}{},
		services: map[uuid.UUID]struct{}{},
		units:    map[uuid.UUID]struct{}{},
	}
}

// topics is what pages show of the changes, by the world before and after them.
func (c *changed) topics(before, after *World) []hub.Topic {
	topics := map[hub.Topic]struct{}{}
	add := func(more []hub.Topic) {
		for _, topic := range more {
			topics[topic] = struct{}{}
		}
	}
	for _, world := range []*World{before, after} {
		for id := range c.services {
			add(world.ServiceTopics(id))
		}
		for id := range c.servers {
			add(world.ServerTopics(id))
		}
	}
	// A unit tells of its own service only.
	for id := range c.units {
		topics[hub.TopicServer(id)] = struct{}{}
		old, newer := before.Reported(id), after.Reported(id)
		same := func(other []Reported, unit Reported) bool {
			for _, o := range other {
				if o.UnitKey == unit.UnitKey && o.Status == unit.Status && proto.SamePtr(o.Address, unit.Address) {
					return true
				}
			}
			return false
		}
		for _, unit := range slices.Concat(old, newer) {
			if same(old, unit) && same(newer, unit) {
				continue
			}
			svc, ok := service.ServiceOf(unit.UnitKey)
			if !ok {
				continue
			}
			add(after.ServiceTopics(svc))
			add(before.ServiceTopics(svc))
		}
	}
	if c.edge {
		topics[hub.TopicSettings] = struct{}{}
	}
	return hub.Sorted(topics)
}

// note adds a change of the topic to the run; only an edge change has no key.
func (c *changed) note(topic string, key *uuid.UUID) {
	switch topic {
	case "server":
		c.servers[*key] = struct{}{}
	case "service":
		c.services[*key] = struct{}{}
	case "unit":
		c.units[*key] = struct{}{}
	case "edge":
		c.edge = true
	}
}

// read starts the cursor below the snapshot's xmin: every transaction under it is in the
// snapshot, and one at or above it that is too only has its changes taken again, which is harmless.
func read(ctx context.Context, st *store.Store) (*World, error) {
	tx, err := snapshot(ctx, st)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	var xmin int64
	err = tx.QueryRow(ctx, "SELECT pg_snapshot_xmin(pg_current_snapshot())::text::bigint").Scan(&xmin)
	if err != nil {
		return nil, err
	}
	ids, err := serviceIDs(ctx, tx)
	if err != nil {
		return nil, err
	}
	services, err := readServices(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	alive, err := servers.AliveIn(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]*servers.Server{}
	for i := range alive {
		byID[alive[i].ID] = &alive[i]
	}
	reported, err := readReported(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	dropped, err := readDropped(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	settings, probes, certificates, err := readEdge(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	targets := buildTargets(byID, services)
	return &World{
		version:      xmin - 1,
		Targets:      targets,
		servers:      byID,
		services:     services,
		reported:     reported,
		dropped:      dropped,
		edge:         settings,
		probes:       probes,
		certificates: certificates,
	}, nil
}

func readEdge(ctx context.Context, db store.DB) (edge.Settings, []edge.Probe, []proto.CertRef, error) {
	settings, err := edge.Load(ctx, db)
	if err != nil {
		return edge.Settings{}, nil, nil, err
	}
	probes, err := edge.LoadProbes(ctx, db)
	if err != nil {
		return edge.Settings{}, nil, nil, err
	}
	certificates, err := edge.LoadCertificates(ctx, db)
	if err != nil {
		return edge.Settings{}, nil, nil, err
	}
	return settings, probes, certificates, nil
}

func serviceIDs(ctx context.Context, db store.DB) ([]uuid.UUID, error) {
	rows, err := db.Query(ctx, "SELECT id FROM services")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// apply reads the keys named as they are now, so taking a change twice or late is harmless.
func (w *World) apply(ctx context.Context, st *store.Store, changed *changed, version int64) (*World, error) {
	tx, err := snapshot(ctx, st)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	next := *w
	next.version = version
	if len(changed.services) > 0 {
		ids := slices.Collect(maps.Keys(changed.services))
		kept := maps.Clone(w.services)
		for id := range changed.services {
			delete(kept, id)
		}
		services, err := readServices(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		maps.Copy(kept, services)
		next.services = kept
		gone := maps.Clone(w.dropped)
		for id, dropped := range gone {
			if _, ok := changed.services[dropped.Service]; ok {
				delete(gone, id)
			}
		}
		dropped, err := readDropped(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		maps.Copy(gone, dropped)
		next.dropped = gone
	}
	if len(changed.servers) > 0 {
		ids := slices.Collect(maps.Keys(changed.servers))
		kept := maps.Clone(w.servers)
		for id := range changed.servers {
			delete(kept, id)
		}
		alive, err := servers.AliveIn(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		for i := range alive {
			kept[alive[i].ID] = &alive[i]
		}
		next.servers = kept
	}
	if len(changed.servers) > 0 || len(changed.services) > 0 {
		targets := buildTargets(next.servers, next.services)
		next.Targets = targets
	}
	if len(changed.units) > 0 {
		ids := slices.Collect(maps.Keys(changed.units))
		units := maps.Clone(w.reported)
		for id := range changed.units {
			delete(units, id)
		}
		reported, err := readReported(ctx, tx, ids)
		if err != nil {
			return nil, err
		}
		maps.Copy(units, reported)
		next.reported = units
	}
	if changed.edge {
		settings, probes, certificates, err := readEdge(ctx, tx)
		if err != nil {
			return nil, err
		}
		next.edge = settings
		next.probes = probes
		next.certificates = certificates
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &next, nil
}

// snapshot is one snapshot for every read, so what is loaded together fits together.
func snapshot(ctx context.Context, st *store.Store) (pgx.Tx, error) {
	return st.Read().BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
}

// readServices is only the services still here; one gone is left out.
func readServices(ctx context.Context, db store.DB, ids []uuid.UUID) (map[uuid.UUID]*Service, error) {
	placed, err := placement.LoadPlaced(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	withIDs, err := service.WithIDs(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	named := map[uuid.UUID]service.Named{}
	for _, svc := range withIDs {
		named[svc.ID] = svc
	}
	current := []uuid.UUID{}
	for _, p := range placed {
		if p.Current != nil {
			current = append(current, *p.Current)
		}
	}
	deployments, err := deploy.WithIDs(ctx, db, current)
	if err != nil {
		return nil, err
	}
	runs := map[uuid.UUID]deploy.Deployment{}
	for _, d := range deployments {
		runs[d.ID] = d
	}
	domains, err := service.DomainsOf(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	credentials, err := service.SealedCredentials(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	pinned, err := placement.Pins(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	pins := map[uuid.UUID][]uuid.UUID{}
	for _, pin := range pinned {
		pins[pin[0]] = append(pins[pin[0]], pin[1])
	}
	out := map[uuid.UUID]*Service{}
	for _, p := range placed {
		id := p.ID
		name, ok := named[id]
		if !ok {
			continue
		}
		svc := &Service{
			Named:   name,
			Domains: domains[id],
			pins:    pins[id],
			placed:  p,
		}
		if p.Current != nil {
			if run, ok := runs[*p.Current]; ok {
				svc.Current = &run
			}
		}
		if sealed, ok := credentials[id]; ok {
			svc.Credentials = &sealed
		}
		out[id] = svc
	}
	return out, nil
}

func readReported(ctx context.Context, db store.DB, servers []uuid.UUID) (map[uuid.UUID][]Reported, error) {
	rows, err := db.Query(ctx,
		`SELECT server_id, unit_key, status, address FROM unit_reports
           WHERE ($1::uuid[] IS NULL OR server_id = ANY($1))
           ORDER BY server_id, unit_key`, servers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]Reported{}
	for rows.Next() {
		var server uuid.UUID
		var row Reported
		var status string
		if err := rows.Scan(&server, &row.UnitKey, &status, &row.Address); err != nil {
			return nil, err
		}
		parsed, err := proto.ParseUnitStatus(status)
		if err != nil {
			return nil, err
		}
		row.Status = parsed
		out[server] = append(out[server], row)
	}
	return out, rows.Err()
}

func readDropped(ctx context.Context, db store.DB, services []uuid.UUID) (map[uuid.UUID]dropped, error) {
	rows, err := db.Query(ctx,
		`SELECT volume_id, service_id, dropped_at FROM dropped_volumes
           WHERE ($1::uuid[] IS NULL OR service_id = ANY($1))`, services)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]dropped{}
	for rows.Next() {
		var volume uuid.UUID
		var d dropped
		if err := rows.Scan(&volume, &d.Service, &d.At); err != nil {
			return nil, err
		}
		out[volume] = d
	}
	return out, rows.Err()
}
