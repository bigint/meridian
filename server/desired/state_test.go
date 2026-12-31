package desired

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/world"
)

// fleet is a service that is live on its nodes, and copies of it that nodes report.
type fleet struct {
	st      *store.Store
	service uuid.UUID
	nodes   map[string]uuid.UUID
}

func newFleet(t *testing.T, runsOn ...string) *fleet {
	t.Helper()
	st := storetest.Open(t)
	settings := service.DefaultSettings(service.SourceKindImage)
	f := &fleet{st: st, service: storetest.Service(t, st, "shop", settings), nodes: map[string]uuid.UUID{}}
	for _, name := range []string{"edge", "one", "two"} {
		f.nodes[name] = storetest.Node(t, st, name)
		storetest.Exec(t, st, "UPDATE servers SET proxy_address = $1 WHERE id = $2", name+":81", f.nodes[name])
	}
	var on []uuid.UUID
	for _, name := range runsOn {
		on = append(on, f.nodes[name])
	}
	storetest.Exec(t, st,
		`INSERT INTO deployments (service_id, kind, image, settings, variables, status, created_at, nodes)
         VALUES ($1, 'manual', 'shop@sha256:1', $2, decode(repeat('00', 28), 'hex'), 'deploying', now(), $3)`, f.service, settings, on)
	storetest.Exec(t, st, "UPDATE deployments SET status = 'active', finished_at = now()")
	return f
}

// reports is a copy the node says it runs, at this address; "" while none is up.
func (f *fleet) reports(t *testing.T, node string, address string) {
	t.Helper()
	storetest.Exec(t, f.st,
		`INSERT INTO unit_reports (server_id, unit_key, deployment_id, status, address, reported_at)
         SELECT $1, $2, id, 'applying', NULLIF($3, ''), now() FROM deployments`,
		f.nodes[node], service.Key(f.service), address)
}

// served is the addresses the node on finds the service at elsewhere.
func (f *fleet) served(t *testing.T, on string) []string {
	t.Helper()
	worlds, err := world.Load(context.Background(), f.st)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := servedElsewhere(worlds.Now(), f.nodes[on], nil, store.Now(), presence.Started{})
	addresses := []string{}
	for _, names := range slices.Collect(maps.Values(elsewhere.Internal)) {
		for _, address := range names["shop"] {
			addresses = append(addresses, address.String())
		}
	}
	return addresses
}

func (f *fleet) want(t *testing.T, on string, want ...string) {
	t.Helper()
	if got := f.served(t, on); !slices.Equal(got, want) {
		t.Fatalf("%s sends to %v, not %v", on, got, want)
	}
}

// Scaled down to one: the other node is stopping its copy, so nothing is sent there.
func TestRemovedCopyIsNotServed(t *testing.T) {
	f := newFleet(t, "one")
	f.reports(t, "one", "10.210.1.2")
	f.reports(t, "two", "10.210.2.2")
	f.want(t, "edge", "10.210.1.2")
	// Its own copy counts too.
	f.want(t, "one")
}

// Moved, with no copy up where it runs now: the one left behind is all there is.
func TestOldCopyServesUntilNewIsUp(t *testing.T) {
	f := newFleet(t, "one")
	f.reports(t, "one", "")
	f.reports(t, "two", "10.210.2.2")
	f.want(t, "edge", "10.210.2.2")
	f.want(t, "one", "10.210.2.2")
}
