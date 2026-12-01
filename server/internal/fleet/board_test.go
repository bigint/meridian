package fleet_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

func TestStateFollowsDriftsOrder(t *testing.T) {
	cases := []struct {
		name             string
		assigned         bool
		versions         []string
		release          string
		reporting, stale bool
		want             string
	}{
		{"no agent, assigned", true, nil, "v1", false, false, fleet.Unknown},
		{"no agent, not assigned", false, []string{"v1"}, "v1", false, false, ""},
		{"stale", true, []string{"v1"}, "v1", true, true, fleet.Stale},
		{"stray", false, []string{"v1"}, "v1", true, false, fleet.Stray},
		{"nothing either way", false, nil, "v1", true, false, ""},
		{"missing", true, nil, "v1", true, false, fleet.Missing},
		{"no release to compare", true, []string{"v1"}, "", true, false, fleet.Unknown},
		{"in sync", true, []string{"v1"}, "v1", true, false, fleet.InSync},
		{"drifted", true, []string{"v1", "v0"}, "v1", true, false, fleet.Drifted},
	}
	for _, c := range cases {
		if got := fleet.State(c.assigned, c.versions, c.release, c.reporting, c.stale); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := fleet.Worst([]string{fleet.InSync, fleet.Stray, fleet.Missing}); got != fleet.Missing {
		t.Fatalf("worst = %q", got)
	}
}

func web1(t *testing.T) []byte {
	_, file, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "testdata", "snapshots", "web-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func report(t *testing.T, st *store.Store, now time.Time, raw []byte) {
	t.Helper()
	var token db.AgentToken
	st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		var err error
		token, _, err = agents.Create(context.Background(), db.New(tx), fmt.Sprint(now.UnixNano()), true, now)
		return err
	})
	snap, err := ingest.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&ingest.Service{Store: st, Now: func() time.Time { return now }}).Apply(context.Background(), snap, token.ID); err != nil {
		t.Fatal(err)
	}
}

func TestDriftOnTheBoard(t *testing.T) {
	st := storetest.NewFromRailsSynced(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	report(t, st, now, web1(t))

	b, err := fleet.Load(context.Background(), db.New(st.ReadDB()), fleet.Filters{}, now)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*fleet.Cell{}
	for _, c := range b.All() {
		byName[c.App.Name()+" @ "+c.Server.Name] = c
	}
	web := byName["web · production @ web-1.example.com"]
	if web == nil {
		t.Fatalf("no cell for web on web-1; cells: %v", keys(byName))
	}
	// The fixture's latest release decides in sync or drifted; either way it
	// runs v42 and has a release to compare with.
	if web.Version() != "v42" || (web.State != fleet.InSync && web.State != fleet.Drifted) {
		t.Fatalf("web on web-1: %+v", web)
	}
	for _, c := range b.All() {
		if c.Server.Name == "web-2.example.com" && c.State != fleet.Unknown {
			t.Fatalf("a server with no agent is unknown, got %q for %s", c.State, c.App.Name())
		}
	}
}

func TestNeedsAttentionListsMissingBeforeStray(t *testing.T) {
	st := storetest.NewFromRailsSynced(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	// web-1 runs tools (Git doesn't place it: stray) and no api if Git put api there.
	report(t, st, now, web1(t))
	b, _ := fleet.Load(context.Background(), db.New(st.ReadDB()), fleet.Filters{}, now)
	items := b.Attention()
	last := -1
	for _, it := range items {
		rank := map[string]int{"unsynced": -1, fleet.Missing: 0, fleet.Drifted: 1, fleet.Stray: 2, fleet.Stale: 3}[it.State]
		if rank < last {
			t.Fatalf("attention out of order: %v", states(items))
		}
		last = rank
	}
}

func TestAStaleServerTurnsItsCellsStale(t *testing.T) {
	st := storetest.NewFromRailsSynced(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	report(t, st, now, web1(t))
	later := now.Add(46 * time.Second)
	b, _ := fleet.Load(context.Background(), db.New(st.ReadDB()), fleet.Filters{}, later)
	for _, c := range b.All() {
		if c.Server.Name == "web-1.example.com" && c.State != fleet.Stale {
			t.Fatalf("%s on web-1 after 46 s of silence: %q", c.App.Name(), c.State)
		}
	}
}

func TestTheBoardIsFastForAFleetOf500ServersAnd200Apps(t *testing.T) {
	st := storetest.NewMigrated(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		ts := store.Time{Time: now}
		if _, err := tx.Exec(`INSERT INTO projects (name, repo_full_name, default_branch, config_globs, direct_commits, config_errors, parse_failures, created_at, updated_at) VALUES ('infra','example/infra','main','[]',0,'[]',0,?,?)`, ts, ts); err != nil {
			return err
		}
		for s := 1; s <= 500; s++ {
			if _, err := tx.Exec(`INSERT INTO servers (machine_id, name, hostname, labels, last_seen_at, created_at, updated_at) VALUES (?,?,?,?,?,?,?)`,
				fmt.Sprintf("m%d", s), fmt.Sprintf("s%d.example.com", s), fmt.Sprintf("s%d.example.com", s), fmt.Sprintf(`{"region":"r%d"}`, s%5), ts, ts, ts); err != nil {
				return err
			}
		}
		for a := 1; a <= 200; a++ {
			if _, err := tx.Exec(`INSERT INTO apps (project_id, service, config_path, destination, kind, hostnames, roles, accessories, secret_names, source_shas, version_path, created_at, updated_at) VALUES (1,?,?,'','other','[]','[]','[]','[]','{}',?,?,?)`,
				fmt.Sprintf("app%d", a), fmt.Sprintf("deploy/app%d.yml", a), fmt.Sprintf("deploy/app%d.version", a), ts, ts); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO releases (app_id, version, commit_sha, committed_at, created_at, updated_at) VALUES (?,?,?,?,?,?)`, a, "v2", "abc", ts, ts, ts); err != nil {
				return err
			}
			for k := 0; k < 5; k++ {
				server := (a*7+k*97)%500 + 1
				if _, err := tx.Exec(`INSERT INTO assignments (app_id, server_id, role, created_at, updated_at) VALUES (?,?,'web',?,?)`, a, server, ts, ts); err != nil {
					return err
				}
				version := "v2"
				if k == 0 && a%10 == 0 {
					version = "v1"
				}
				if _, err := tx.Exec(`INSERT INTO placements (server_id, app_id, container_id, name, kind, service, role, destination, version, state, observed_at) VALUES (?,?,?,?,'app',?,'web','',?,'running',?)`,
					server, a, fmt.Sprintf("c%d-%d", a, k), "n", fmt.Sprintf("app%d", a), version, ts); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	b, err := fleet.Load(ctx, db.New(st.ReadDB()), fleet.Filters{}, now)
	if err != nil {
		t.Fatal(err)
	}
	groups := b.Groups()
	elapsed := time.Since(start)
	if len(b.All()) != 1000 || len(groups) == 0 {
		t.Fatalf("%d cells, %d groups", len(b.All()), len(groups))
	}
	if b.Summary()[fleet.Drifted] != 20 {
		t.Fatalf("summary = %v", b.Summary())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("the board took %v for 500 servers", elapsed)
	}
}

func keys(m map[string]*fleet.Cell) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func states(items []fleet.AttentionItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.State)
	}
	return out
}
