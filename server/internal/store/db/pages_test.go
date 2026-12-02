package db_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// ListServersByHosts matches a host against both a server's hostname and its
// name, for one host or many.
func TestListServersByHostsMatchesHostnameOrName(t *testing.T) {
	ctx := context.Background()
	st := storetest.NewMigrated(t)
	ts := store.Time{Time: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		for _, s := range []struct{ machine, name, hostname string }{
			{"m1", "web-1", "web-1.example.com"},
			{"m2", "db-1", "10.0.0.2"},
			{"m3", "cache-1", "cache-1.example.com"},
		} {
			if _, err := tx.Exec(`INSERT INTO servers (machine_id, name, hostname, last_seen_at, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
				s.machine, s.name, s.hostname, ts, ts, ts); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	q := db.New(st.ReadDB())

	for _, tc := range []struct {
		hosts []string
		want  []string
	}{
		{[]string{"web-1.example.com"}, []string{"web-1"}},
		{[]string{"db-1"}, []string{"db-1"}},
		{[]string{"web-1.example.com", "db-1"}, []string{"web-1", "db-1"}},
		{[]string{"nowhere"}, nil},
	} {
		servers, err := q.ListServersByHosts(ctx, db.ListServersByHostsParams{Hostnames: tc.hosts, Names: tc.hosts})
		if err != nil {
			t.Fatalf("%v: %v", tc.hosts, err)
		}
		var got []string
		for _, s := range servers {
			got = append(got, s.Name)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%v: got %v, want %v", tc.hosts, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%v: got %v, want %v", tc.hosts, got, tc.want)
			}
		}
	}
}
