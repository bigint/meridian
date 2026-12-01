package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var appTables = []string{
	"accounts", "agent_tokens", "apps", "assignments", "deploys", "events",
	"placements", "projects", "releases", "secret_names", "servers", "sessions", "users",
}

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "meridian.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// loadSQL runs a .dump file on the write connection, outside WriteTx because
// the dump carries its own BEGIN and COMMIT.
func loadSQL(t *testing.T, s *Store, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.write.ExecContext(context.Background(), string(b)); err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
}

func openRails(t *testing.T) *Store {
	t.Helper()
	s := openTemp(t)
	loadSQL(t, s, "testdata/rails.sql")
	return s
}

func queryStrings(t *testing.T, s *Store, q string) []string {
	t.Helper()
	rows, err := s.ReadDB().Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.ReadDB().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// snapshot captures every table's SQL and every row of every table, so a test
// can prove a second Migrate changed nothing.
func snapshot(t *testing.T, s *Store) map[string][]string {
	t.Helper()
	snap := map[string][]string{
		"schema": queryStrings(t, s, "SELECT name || ':' || COALESCE(sql, '') FROM sqlite_master ORDER BY name"),
	}
	for _, name := range queryStrings(t, s, "SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name") {
		cols := queryStrings(t, s, "SELECT group_concat('\"' || name || '\"') FROM pragma_table_info('"+name+"')")
		snap[name] = queryStrings(t, s, "SELECT json_array("+cols[0]+") AS row FROM \""+name+"\" ORDER BY row")
		if name == "meridian_migrations" {
			// applied_at differs per run; the versions are what matter.
			snap[name] = queryStrings(t, s, "SELECT version FROM meridian_migrations ORDER BY version")
		}
	}
	return snap
}

func TestMigrateCreatesSchemaInEmptyDatabase(t *testing.T) {
	s := openTemp(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	got := queryStrings(t, s, `SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name <> 'meridian_migrations' ORDER BY name`)
	if !reflect.DeepEqual(got, appTables) {
		t.Fatalf("tables = %v, want %v", got, appTables)
	}
	if v := queryStrings(t, s, "SELECT version FROM meridian_migrations"); !reflect.DeepEqual(v, []string{"1"}) {
		t.Fatalf("versions = %v", v)
	}
}

func TestMigrateAdoptsLastRailsRelease(t *testing.T) {
	s := openRails(t)
	before := queryStrings(t, s, "SELECT version FROM schema_migrations ORDER BY version")
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "users"); n != 1 {
		t.Fatalf("users = %d, want 1", n)
	}
	if v := queryStrings(t, s, "SELECT version FROM meridian_migrations"); !reflect.DeepEqual(v, []string{"1"}) {
		t.Fatalf("versions = %v", v)
	}
	if after := queryStrings(t, s, "SELECT version FROM schema_migrations ORDER BY version"); !reflect.DeepEqual(before, after) {
		t.Fatalf("schema_migrations changed: %v -> %v", before, after)
	}
}

// A v0.1.8 install, the last release, upgrades: its projects gain
// checked_at, counted from the upgrade, and sync_error.
func TestMigrateUpgradesV018(t *testing.T) {
	s := openRails(t)
	for _, q := range []string{
		"DELETE FROM schema_migrations WHERE version = '" + LastRailsVersion + "'",
		"ALTER TABLE projects DROP COLUMN checked_at",
		"ALTER TABLE projects DROP COLUMN sync_error",
		"INSERT INTO projects (name, repo_full_name, created_at, updated_at) VALUES ('infra', 'example/infra', '2026-11-28 12:00:00', '2026-11-28 12:00:00')",
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "projects"); n != 1 {
		t.Fatalf("projects = %d, want 1", n)
	}
	var checked sql.NullString
	var syncError sql.NullString
	if err := s.write.QueryRow("SELECT checked_at, sync_error FROM projects").Scan(&checked, &syncError); err != nil {
		t.Fatal(err)
	}
	if !checked.Valid || syncError.Valid {
		t.Fatalf("checked_at = %v, sync_error = %v", checked, syncError)
	}
}

func TestMigrateRefusesOlderRails(t *testing.T) {
	s := openRails(t)
	if _, err := s.write.Exec("DELETE FROM schema_migrations WHERE version >= ?", V018Version); err != nil {
		t.Fatal(err)
	}
	err := Migrate(context.Background(), s)
	if !errors.Is(err, ErrOlderRails) {
		t.Fatalf("err = %v, want ErrOlderRails", err)
	}
	if !strings.Contains(err.Error(), "upgrade to "+OldestRelease+" first") {
		t.Fatalf("err = %q, want upgrade hint", err)
	}
	if n := count(t, s, "users"); n != 1 {
		t.Fatalf("users = %d, want 1", n)
	}
	assertNoMigrationsTable(t, s)
}

func TestMigrateRefusesNewerDatabase(t *testing.T) {
	s := openRails(t)
	if _, err := s.write.Exec("INSERT INTO schema_migrations (version) VALUES ('20991231000000')"); err != nil {
		t.Fatal(err)
	}
	err := Migrate(context.Background(), s)
	if !errors.Is(err, ErrNewerDatabase) {
		t.Fatalf("err = %v, want ErrNewerDatabase", err)
	}
	if !strings.Contains(err.Error(), "newer Meridian than this server knows") {
		t.Fatalf("err = %q", err)
	}
	assertNoMigrationsTable(t, s)
}

func assertNoMigrationsTable(t *testing.T, s *Store) {
	t.Helper()
	if n := queryStrings(t, s, "SELECT name FROM sqlite_master WHERE name = 'meridian_migrations'"); len(n) != 0 {
		t.Fatal("a refused run left a meridian_migrations table")
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *Store{"empty": openTemp, "rails": openRails} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := context.Background()
			if err := Migrate(ctx, s); err != nil {
				t.Fatal(err)
			}
			first := snapshot(t, s)
			if err := Migrate(ctx, s); err != nil {
				t.Fatalf("second Migrate: %v", err)
			}
			if second := snapshot(t, s); !reflect.DeepEqual(first, second) {
				t.Fatalf("second Migrate changed the database:\n%v\n%v", first, second)
			}
		})
	}
}

func TestFreshSchemaMatchesRails(t *testing.T) {
	fresh := openTemp(t)
	if err := Migrate(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	rails := openRails(t)

	in := "'" + strings.Join(appTables, "','") + "'"
	q := `SELECT sql FROM sqlite_master WHERE sql IS NOT NULL AND
		((type = 'table' AND name IN (` + in + `)) OR (type = 'index' AND tbl_name IN (` + in + `)))`
	a, b := queryStrings(t, fresh, q), queryStrings(t, rails, q)
	sort.Strings(a)
	sort.Strings(b)
	if len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Fatalf("schema differs from Rails:\nfresh: %q\nrails: %q", a, b)
	}
}
