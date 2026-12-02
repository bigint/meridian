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
	"accounts", "agent_tokens", "apps", "assignments", "builds", "deploys", "events", "global_secrets",
	"placements", "projects", "releases", "secret_names", "secret_values", "servers", "sessions", "unit_reports", "users",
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
	if v := queryStrings(t, s, "SELECT version FROM meridian_migrations"); !reflect.DeepEqual(v, []string{"1", "2", "3"}) {
		t.Fatalf("versions = %v", v)
	}
}

func TestMigrateAdoptsV01(t *testing.T) {
	s := openV01(t)
	before := queryStrings(t, s, "SELECT version FROM schema_migrations ORDER BY version")
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "users"); n != 1 {
		t.Fatalf("users = %d, want 1", n)
	}
	if v := queryStrings(t, s, "SELECT version FROM meridian_migrations"); !reflect.DeepEqual(v, []string{"1", "2", "3"}) {
		t.Fatalf("versions = %v", v)
	}
	if after := queryStrings(t, s, "SELECT version FROM schema_migrations ORDER BY version"); !reflect.DeepEqual(before, after) {
		t.Fatalf("schema_migrations changed: %v -> %v", before, after)
	}
}

// A v0.1.8 install, the last release, upgrades: its projects gain
// checked_at, counted from the upgrade, and sync_error.
func TestMigrateUpgradesV018(t *testing.T) {
	s := openV01(t)
	for _, q := range []string{
		"DELETE FROM schema_migrations WHERE version = '" + LastV01Version + "'",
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

func TestMigrateRefusesOlderV01(t *testing.T) {
	s := openV01(t)
	if _, err := s.write.Exec("DELETE FROM schema_migrations WHERE version >= ?", V018Version); err != nil {
		t.Fatal(err)
	}
	err := Migrate(context.Background(), s)
	if !errors.Is(err, ErrOlderV01) {
		t.Fatalf("err = %v, want ErrOlderV01", err)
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
	s := openV01(t)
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
	for name, open := range map[string]func(*testing.T) *Store{"empty": openTemp, "v0.1": openV01} {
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

func TestFreshSchemaMatchesV01(t *testing.T) {
	fresh := openTemp(t)
	if err := Migrate(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	v01 := openV01(t)
	if err := Migrate(context.Background(), v01); err != nil {
		t.Fatal(err)
	}

	in := "'" + strings.Join(appTables, "','") + "'"
	q := `SELECT sql FROM sqlite_master WHERE sql IS NOT NULL AND
		((type = 'table' AND name IN (` + in + `)) OR (type = 'index' AND tbl_name IN (` + in + `)))`
	a, b := queryStrings(t, fresh, q), queryStrings(t, v01, q)
	sort.Strings(a)
	sort.Strings(b)
	if len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Fatalf("schema differs from v0.1:\nfresh: %q\nv0.1:  %q", a, b)
	}
}

// A v0.1 database migrates to 0002: existing projects are ci projects, apps
// gain empty config text and no redeploys, and the node tables exist.
func TestMigrate0002(t *testing.T) {
	s := openV01(t)
	if _, err := s.write.Exec("INSERT INTO projects (name, repo_full_name, last_synced_sha, created_at, updated_at) VALUES ('infra', 'example/infra', 'abc123', '2026-11-28 12:00:00', '2026-11-28 12:00:00')"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if n := queryStrings(t, s, "SELECT id FROM projects WHERE last_synced_sha IS NULL"); len(n) != 1 {
		t.Fatalf("last_synced_sha not reset: %d projects have none, want 1", len(n))
	}
	if got := queryStrings(t, s, "SELECT DISTINCT deploy_mode FROM projects"); !reflect.DeepEqual(got, []string{"ci"}) {
		t.Fatalf("deploy_mode = %v, want [ci]", got)
	}
	if got := queryStrings(t, s, "SELECT version FROM meridian_migrations ORDER BY version"); !reflect.DeepEqual(got, []string{"1", "2", "3"}) {
		t.Fatalf("versions = %v", got)
	}
	for _, table := range []string{"secret_values", "unit_reports"} {
		if n := queryStrings(t, s, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = '"+table+"'"); len(n) != 1 {
			t.Fatalf("table %s missing", table)
		}
	}
	// A deploy's status reads one project's reports of one unit.
	if n := queryStrings(t, s, "SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'index_unit_reports_on_project_id_and_unit_key'"); len(n) != 1 {
		t.Fatal("index on unit_reports (project_id, unit_key) missing")
	}
	for _, q := range []string{
		"INSERT INTO apps (project_id, service, config_path, created_at, updated_at) VALUES ((SELECT id FROM projects LIMIT 1), 'web', 'config/deploy.yml', '2026-11-28 12:00:00', '2026-11-28 12:00:00')",
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var files string
	var redeploys int
	if err := s.write.QueryRow("SELECT config_files, redeploys FROM apps").Scan(&files, &redeploys); err != nil {
		t.Fatal(err)
	}
	if files != "{}" || redeploys != 0 {
		t.Fatalf("config_files = %q, redeploys = %d", files, redeploys)
	}
}

// Deleting a server or project takes its dependent rows with it, except a
// project's unit reports, which outlive it.
func TestNodeTablesCascade(t *testing.T) {
	s := openTemp(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO projects (id, name, repo_full_name, created_at, updated_at) VALUES (1, 'infra', 'example/infra', 'x', 'x')",
		"INSERT INTO servers (id, name, hostname, created_at, updated_at) VALUES (1, 's', 'h', 'x', 'x')",
		"INSERT INTO secret_values (project_id, name, nonce, ciphertext, created_at, updated_at) VALUES (1, 'A', x'00', x'00', 'x', 'x')",
		"INSERT INTO unit_reports (server_id, project_id, unit_key, version, fingerprint, status, reported_at) VALUES (1, 1, 'k', 'v', 'f', 'running', 'x')",
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.write.Exec("INSERT INTO unit_reports (server_id, project_id, unit_key, version, fingerprint, status, reported_at) VALUES (99, 1, 'k', 'v', 'f', 'running', 'x')"); err == nil {
		t.Fatal("report for a missing server was accepted")
	}
	if _, err := s.write.Exec("DELETE FROM projects WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "secret_values"); n != 0 {
		t.Fatalf("secret_values = %d after project delete, want 0", n)
	}
	if n := count(t, s, "unit_reports"); n != 1 {
		t.Fatalf("unit_reports = %d after project delete, want 1", n)
	}
	if _, err := s.write.Exec("DELETE FROM servers WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "unit_reports"); n != 0 {
		t.Fatalf("unit_reports = %d after server delete, want 0", n)
	}
}

// A v0.1 database migrates to 0003: servers gain a role and the build
// server's SSH settings, apps gain the push switches, and the build tables
// exist with their constraints.
func TestMigrate0003(t *testing.T) {
	s := openV01(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) error { _, err := s.write.Exec(q); return err }
	for _, q := range []string{
		"INSERT INTO projects (id, name, repo_full_name, created_at, updated_at) VALUES (1, 'infra', 'example/infra', 'x', 'x')",
		"INSERT INTO servers (id, name, hostname, created_at, updated_at) VALUES (1, 's', 'h', 'x', 'x')",
		"INSERT INTO apps (project_id, service, config_path, created_at, updated_at) VALUES (1, 'web', 'config/deploy.yml', 'x', 'x')",
	} {
		if err := exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var role string
	var addr, user, hostKey sql.NullString
	var port sql.NullInt64
	if err := s.write.QueryRow("SELECT role, ssh_address, ssh_user, ssh_port, ssh_host_key FROM servers").Scan(&role, &addr, &user, &port, &hostKey); err != nil {
		t.Fatal(err)
	}
	if role != "" || addr.Valid || user.Valid || port.Valid || hostKey.Valid {
		t.Fatalf("new server: role %q, ssh %v %v %v %v", role, addr, user, port, hostKey)
	}
	if err := exec("UPDATE servers SET role = 'build'"); err != nil {
		t.Fatalf("role build: %v", err)
	}
	if err := exec("UPDATE servers SET role = 'boss'"); err == nil {
		t.Fatal("role 'boss' was accepted")
	}
	var buildOnPush, deployOnPush bool
	if err := s.write.QueryRow("SELECT build_on_push, deploy_on_push FROM apps").Scan(&buildOnPush, &deployOnPush); err != nil {
		t.Fatal(err)
	}
	if buildOnPush || deployOnPush {
		t.Fatalf("build_on_push = %v, deploy_on_push = %v", buildOnPush, deployOnPush)
	}
	if err := exec("INSERT INTO global_secrets (name, nonce, ciphertext, updated_at) VALUES ('build_ssh_key', x'00', x'00', 'x')"); err != nil {
		t.Fatal(err)
	}
	if err := exec("INSERT INTO global_secrets (name, nonce, ciphertext, updated_at) VALUES ('build_ssh_key', x'00', x'00', 'x')"); err == nil {
		t.Fatal("a second global secret of the same name was accepted")
	}
	build := func(sha, status string) error {
		return exec("INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, created_at) VALUES (1, 'example/app', '" + sha + "', 'registry.example/app', 'abc', '" + status + "', 'x')")
	}
	if err := build("abc", "queued"); err != nil {
		t.Fatal(err)
	}
	var log string
	if err := s.write.QueryRow("SELECT log FROM builds").Scan(&log); err != nil || log != "" {
		t.Fatalf("log = %q, %v", log, err)
	}
	if err := build("abc", "queued"); err == nil {
		t.Fatal("a second build of the same image and commit was accepted")
	}
	if err := build("def", "exploded"); err == nil {
		t.Fatal("status 'exploded' was accepted")
	}
	if n := queryStrings(t, s, "SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'builds' AND sql LIKE '%status%created_at%'"); len(n) != 1 {
		t.Fatalf("index on builds (status, created_at): %v", n)
	}
}

// Deleting a project takes its builds with it. A fresh database, since the
// v0.1 dump turns foreign keys off on its connection.
func TestBuildsCascade(t *testing.T) {
	s := openTemp(t)
	if err := Migrate(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO projects (id, name, repo_full_name, created_at, updated_at) VALUES (1, 'infra', 'example/infra', 'x', 'x')",
		"INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, created_at) VALUES (1, 'example/app', 'abc', 'registry.example/app', 'abc', 'x')",
		"DELETE FROM projects WHERE id = 1",
	} {
		if _, err := s.write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, "builds"); n != 0 {
		t.Fatalf("builds = %d after project delete, want 0", n)
	}
}
