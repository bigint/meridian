package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

var appTables = []string{
	"accounts", "agent_tokens", "deployments", "events", "global_secrets", "invites", "join_tokens",
	"placements", "projects", "servers", "services", "sessions", "unit_reports", "users", "variables",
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

func openV01(t *testing.T) *Store {
	t.Helper()
	s := openTemp(t)
	loadSQL(t, s, "testdata/v01.sql")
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

func TestMigrateFreshSchema(t *testing.T) {
	s := openTemp(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	got := queryStrings(t, s, `SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name <> 'meridian_migrations' ORDER BY name`)
	if !reflect.DeepEqual(got, appTables) {
		t.Fatalf("tables = %v, want %v", got, appTables)
	}
	if v := queryStrings(t, s, "SELECT version FROM meridian_migrations ORDER BY version"); !reflect.DeepEqual(v, []string{"1", "2"}) {
		t.Fatalf("versions = %v", v)
	}
}

func TestMigrateRefusesV0x(t *testing.T) {
	s := openV01(t)
	if err := Migrate(context.Background(), s); !errors.Is(err, ErrOldDatabase) {
		t.Fatalf("Migrate = %v, want ErrOldDatabase", err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := openTemp(t)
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
}

func TestDeletingServiceCascades(t *testing.T) {
	s := openTemp(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO projects (id, name, created_at, updated_at) VALUES (1, 'p', '', '')`,
		`INSERT INTO services (id, project_id, name, settings, created_at, updated_at) VALUES (1, 1, 'web', '{}', '', '')`,
		`INSERT INTO variables (service_id, name, nonce, ciphertext, updated_at) VALUES (1, 'A', x'00', x'00', '')`,
		`INSERT INTO deployments (service_id, kind, settings, created_at) VALUES (1, 'manual', '{}', '')`,
		`DELETE FROM projects WHERE id = 1`,
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, table := range []string{"services", "variables", "deployments"} {
		if n := count(t, s, table); n != 0 {
			t.Errorf("%s has %d rows after the project was deleted", table, n)
		}
	}
}
