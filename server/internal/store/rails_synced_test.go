package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// The JSON columns a Rails sync wrote scan into their types.
func TestReadsWhatRailsWrote(t *testing.T) {
	s := storetest.NewFromRailsSynced(t)
	ctx := context.Background()
	rdb := s.ReadDB()

	t.Run("project", func(t *testing.T) {
		var p db.Project
		if err := rdb.QueryRowContext(ctx, `SELECT config_globs, last_synced_sha, config_errors FROM projects`).
			Scan(&p.ConfigGlobs, &p.LastSyncedSha, &p.ConfigErrors); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.ConfigGlobs, store.Strings{"deploy/*.yml"}) {
			t.Errorf("ConfigGlobs = %v", p.ConfigGlobs)
		}
		if want := strings.Repeat("a", 40); p.LastSyncedSha.String != want {
			t.Errorf("LastSyncedSha = %q, want %q", p.LastSyncedSha.String, want)
		}
		if len(p.ConfigErrors) != 1 {
			t.Fatalf("ConfigErrors = %+v, want one", p.ConfigErrors)
		}
		e := p.ConfigErrors[0]
		if e.File == nil || *e.File != "deploy/broken.yml" || e.Line == nil || *e.Line != 6 {
			t.Errorf("ConfigErrors[0] = %+v", e)
		}
	})

	app := func(t *testing.T, service, destination string) db.App {
		t.Helper()
		var a db.App
		err := rdb.QueryRowContext(ctx,
			`SELECT hostnames, roles, accessories, source_shas FROM apps WHERE service = ? AND destination = ?`,
			service, destination).Scan(&a.Hostnames, &a.Roles, &a.Accessories, &a.SourceShas)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	t.Run("app web production", func(t *testing.T) {
		a := app(t, "web", "production")
		want := store.Roles{
			{Name: "job", Hosts: []string{"jobs-1.example.com"}, Proxy: false},
			{Name: "web", Hosts: []string{"web-1.example.com", "web-2.example.com"}, Proxy: true},
		}
		if len(a.Roles) != len(want) {
			t.Fatalf("Roles = %+v", a.Roles)
		}
		for i := range want {
			if a.Roles[i].Name != want[i].Name || a.Roles[i].Proxy != want[i].Proxy || !slices.Equal(a.Roles[i].Hosts, want[i].Hosts) {
				t.Errorf("Roles[%d] = %+v, want %+v", i, a.Roles[i], want[i])
			}
		}
		if !slices.Equal(a.Hostnames, store.Strings{"shop.example.com"}) {
			t.Errorf("Hostnames = %v", a.Hostnames)
		}
		keys := make([]string, 0, len(a.SourceShas))
		for k := range a.SourceShas {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if wantKeys := []string{"deploy/web.production.version", "deploy/web.production.yml", "deploy/web.yml"}; !slices.Equal(keys, wantKeys) {
			t.Errorf("SourceShas keys = %v, want %v", keys, wantKeys)
		}
	})

	t.Run("app api", func(t *testing.T) {
		a := app(t, "api", "")
		if len(a.Accessories) != 1 || a.Accessories[0].Image != "postgres:17" {
			t.Errorf("Accessories = %+v", a.Accessories)
		}
	})

	t.Run("secret name", func(t *testing.T) {
		var apps store.Strings
		if err := rdb.QueryRowContext(ctx, `SELECT apps FROM secret_names WHERE name = 'KAMAL_REGISTRY_PASSWORD'`).Scan(&apps); err != nil {
			t.Fatal(err)
		}
		if want := (store.Strings{"api", "blog", "web · production", "web · staging"}); !slices.Equal(apps, want) {
			t.Errorf("Apps = %v, want %v", apps, want)
		}
	})

	t.Run("server labels", func(t *testing.T) {
		rows, err := rdb.QueryContext(ctx, `SELECT labels FROM servers`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var labels store.StringMap
			if err := rows.Scan(&labels); err != nil {
				t.Fatal(err)
			}
			n++
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if n != 5 {
			t.Errorf("scanned %d servers, want 5", n)
		}
	})

	t.Run("event", func(t *testing.T) {
		var details store.Details
		if err := rdb.QueryRowContext(ctx, `SELECT details FROM events WHERE action = 'app.deploy.success'`).Scan(&details); err != nil {
			t.Fatal(err)
		}
		if details["by"] != "Git" {
			t.Errorf("details[by] = %v, want Git", details["by"])
		}
	})

	t.Run("release committed_at", func(t *testing.T) {
		rows, err := rdb.QueryContext(ctx, `SELECT CAST(committed_at AS TEXT) FROM releases`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var wholeSecond bool
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var at store.Time
			if err := at.Scan(raw); err != nil {
				t.Errorf("committed_at %q does not scan: %v", raw, err)
			}
			wholeSecond = wholeSecond || !strings.Contains(raw, ".")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		// Rails writes a whole-second datetime without a fraction.
		if !wholeSecond {
			t.Error("no release has a committed_at without a fraction")
		}
	})
}
