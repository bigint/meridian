package placement_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/placement"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

// node joins a node with free bytes of memory and returns its id.
func node(t *testing.T, st *store.Store, name, ip string, free int64) int64 {
	t.Helper()
	ctx := context.Background()
	tok, err := join.CreateToken(ctx, st, []string{"node"}, now)
	if err != nil {
		t.Fatal(err)
	}
	res, err := join.Join(ctx, st, nodeapi.JoinRequest{Token: tok, Hostname: name, MachineID: name, PublicIP: ip}, now)
	if err != nil {
		t.Fatal(err)
	}
	if free >= 0 {
		write(t, st, func(q *db.Queries) error {
			return q.SetServerMemoryFree(ctx, db.SetServerMemoryFreeParams{MemoryFree: sql.NullInt64{Int64: free, Valid: true}, ID: res.ServerID})
		})
	}
	return res.ServerID
}

func write(t *testing.T, st *store.Store, f func(q *db.Queries) error) {
	t.Helper()
	if err := st.WriteTx(context.Background(), func(tx *sql.Tx) error { return f(db.New(tx)) }); err != nil {
		t.Fatal(err)
	}
}

func newService(t *testing.T, st *store.Store) int64 {
	t.Helper()
	raw, _ := json.Marshal(service.Defaults(service.KindRepo))
	var id int64
	write(t, st, func(q *db.Queries) error {
		p, err := q.CreateProject(context.Background(), db.CreateProjectParams{Name: "shop", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		svc, err := q.CreateService(context.Background(), db.CreateServiceParams{ProjectID: p.ID, Name: "web", Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		id = svc.ID
		return err
	})
	return id
}

func service_(t *testing.T, st *store.Store, id int64) db.GetServiceRow {
	t.Helper()
	s, err := db.New(st.ReadDB()).GetService(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var domainPattern = regexp.MustCompile(`^web-shop-[0-9a-f]{4}\.203-0-113-2\.sslip\.io$`)

func TestPlacementMostFreeMemory(t *testing.T) {
	st := storetest.NewMigrated(t)
	node(t, st, "small", "203.0.113.1", 1<<30)
	big := node(t, st, "big", "203.0.113.2", 4<<30)
	node(t, st, "twin", "203.0.113.3", 4<<30)
	node(t, st, "unknown", "203.0.113.4", -1)
	id := newService(t, st)
	got, err := placement.Place(context.Background(), st, id)
	if err != nil {
		t.Fatal(err)
	}
	if got != big {
		t.Fatalf("placed on %d, want %d", got, big)
	}
	svc := service_(t, st, id)
	if svc.ServerID.Int64 != big || !domainPattern.MatchString(svc.Domain.String) {
		t.Fatalf("service = server %d, domain %q", svc.ServerID.Int64, svc.Domain.String)
	}
}

func TestPlacementSticky(t *testing.T) {
	st := storetest.NewMigrated(t)
	first := node(t, st, "first", "203.0.113.2", 1<<30)
	id := newService(t, st)
	if _, err := placement.Place(context.Background(), st, id); err != nil {
		t.Fatal(err)
	}
	domain := service_(t, st, id).Domain.String
	node(t, st, "roomier", "203.0.113.9", 8<<30)
	got, err := placement.Place(context.Background(), st, id)
	if err != nil {
		t.Fatal(err)
	}
	if got != first || service_(t, st, id).Domain.String != domain {
		t.Fatalf("moved to %d, domain %q (was %q)", got, service_(t, st, id).Domain.String, domain)
	}
}

func TestPlacementNoNode(t *testing.T) {
	st := storetest.NewMigrated(t)
	if _, err := placement.Place(context.Background(), st, newService(t, st)); err != placement.ErrNoNode {
		t.Fatalf("err = %v", err)
	}
}
