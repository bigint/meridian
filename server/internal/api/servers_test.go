package api

import (
	"strings"
	"testing"

	"github.com/bigint/meridian/server/internal/builds"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

// rolesServer is the projects server over an empty database with three
// servers, a ci project and two nodes projects.
func rolesServer(t *testing.T, v *vault.Vault) *projectsServer {
	t.Helper()
	s := newProjectsServer(t, storetest.NewMigrated(t))
	s.deps.Vault = v
	s.handler = NewHandler(s.deps)
	for _, q := range []string{
		"INSERT INTO servers (id, name, hostname, created_at, updated_at) VALUES (1, 'alpha', 'alpha', '2026-12-01 12:00:00', '2026-12-01 12:00:00'), (2, 'beta', 'beta', '2026-12-01 12:00:00', '2026-12-01 12:00:00'), (3, 'gamma', 'gamma', '2026-12-01 12:00:00', '2026-12-01 12:00:00')",
		"INSERT INTO projects (id, name, repo_full_name, deploy_mode, created_at, updated_at) VALUES (1, 'ci', 'example/ci', 'ci', '2026-12-01 12:00:00', '2026-12-01 12:00:00'), (2, 'n1', 'example/n1', 'nodes', '2026-12-01 12:00:00', '2026-12-01 12:00:00'), (3, 'n2', 'example/n2', 'nodes', '2026-12-01 12:00:00', '2026-12-01 12:00:00')",
	} {
		s.exec(t, q)
	}
	return s
}

func TestSetRoleBuildNeedsAddress(t *testing.T) {
	s := rolesServer(t, nil)
	for _, body := range []string{`{"role":"build"}`, `{"role":"build","ssh_address":"  "}`} {
		w := s.call("PUT", "/api/servers/1/role", body)
		if w.Code != 422 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		errs := decode[struct {
			Errors map[string][]string `json:"errors"`
		}](t, w)
		if len(errs.Errors["ssh_address"]) == 0 {
			t.Fatalf("%s: errors = %v, want ssh_address", body, errs.Errors)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM servers WHERE role != ''`); n != 0 {
		t.Fatalf("%d servers have a role after a refused change", n)
	}

	w := s.call("PUT", "/api/servers/1/role", `{"role":"build","ssh_address":"10.0.0.5","ssh_user":"deploy","ssh_port":2222}`)
	if w.Code != 204 {
		t.Fatalf("set build: %d %s", w.Code, w.Body)
	}
	detail := decode[struct {
		Role      string  `json:"role"`
		Address   *string `json:"ssh_address"`
		User      *string `json:"ssh_user"`
		Port      *int    `json:"ssh_port"`
		KeyPinned bool    `json:"ssh_host_key_pinned"`
	}](t, s.call("GET", "/api/servers/1", ""))
	if detail.Role != "build" || detail.Address == nil || *detail.Address != "10.0.0.5" || detail.User == nil || *detail.User != "deploy" || detail.Port == nil || *detail.Port != 2222 || detail.KeyPinned {
		t.Fatalf("detail = %+v", detail)
	}
	if e := s.newestEvent(t); e.action != "server.role" || !e.subjectID.Valid || e.subjectID.Int64 != 1 {
		t.Fatalf("event = %+v", e)
	}

	if w := s.call("PUT", "/api/servers/1/role", `{"role":"boss"}`); w.Code != 422 {
		t.Fatalf("role boss: %d %s", w.Code, w.Body)
	}
	if w := s.call("PUT", "/api/servers/99/role", `{"role":"node"}`); w.Code != 404 {
		t.Fatalf("missing server: %d %s", w.Code, w.Body)
	}
}

func TestOnlyOneBuildServer(t *testing.T) {
	s := rolesServer(t, nil)
	if w := s.call("PUT", "/api/servers/1/role", `{"role":"build","ssh_address":"10.0.0.5"}`); w.Code != 204 {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	w := s.call("PUT", "/api/servers/2/role", `{"role":"build","ssh_address":"10.0.0.6"}`)
	if w.Code != 422 {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
	errs := decode[struct {
		Errors map[string][]string `json:"errors"`
	}](t, w)
	if got := errs.Errors["role"]; len(got) != 1 || got[0] != "another server already builds: alpha" {
		t.Fatalf("errors = %v", errs.Errors)
	}
	// The build server may save its own settings again.
	if w := s.call("PUT", "/api/servers/1/role", `{"role":"build","ssh_address":"10.0.0.7"}`); w.Code != 204 {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
	// Once it gives up the role, another may take it.
	if w := s.call("PUT", "/api/servers/1/role", `{"role":""}`); w.Code != 204 {
		t.Fatalf("give up: %d %s", w.Code, w.Body)
	}
	if w := s.call("PUT", "/api/servers/2/role", `{"role":"build","ssh_address":"10.0.0.6"}`); w.Code != 204 {
		t.Fatalf("take over: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM servers WHERE ssh_address IS NOT NULL OR ssh_user IS NOT NULL OR ssh_port IS NOT NULL`); n != 1 {
		t.Fatalf("%d servers keep SSH settings, want only the build server", n)
	}
}

func TestNodeRoleChangeSyncsNodesProjects(t *testing.T) {
	s := rolesServer(t, nil)
	step := func(body string, want []syncCall) {
		t.Helper()
		before := len(s.syncs.seen())
		if w := s.call("PUT", "/api/servers/1/role", body); w.Code != 204 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		got := s.syncs.seen()[before:]
		if len(got) != len(want) {
			t.Fatalf("%s: syncs = %v, want %v", body, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: syncs = %v, want %v", body, got, want)
			}
		}
	}
	both := []syncCall{{2, true}, {3, true}}
	step(`{"role":"node"}`, both)
	step(`{"role":"node"}`, nil) // no change
	step(`{"role":"build","ssh_address":"10.0.0.5"}`, both)
	step(`{"role":""}`, nil)
	step(`{"role":"node"}`, both)
	step(`{"role":""}`, both)
}

func TestAcceptHostKeyClearsThePin(t *testing.T) {
	s := rolesServer(t, nil)
	s.exec(t, `UPDATE servers SET role = 'build', ssh_address = '10.0.0.5', ssh_host_key = 'ssh-ed25519 AAAA' WHERE id = 1`)
	type keyState struct {
		KeyPinned  bool `json:"ssh_host_key_pinned"`
		KeyChanged bool `json:"ssh_host_key_changed"`
	}
	if got := decode[keyState](t, s.call("GET", "/api/servers/1", "")); !got.KeyPinned || got.KeyChanged {
		t.Fatalf("pinned key = %+v, want pinned and unchanged", got)
	}
	// The runner leaves queued builds saying the key changed.
	s.exec(t, `INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, error, created_at) VALUES (2, 'example/n1', 'abc', 'example/n1', 'abc', 'queued', ?, '2026-12-01 12:00:00')`, builds.HostKeyChanged)
	if got := decode[keyState](t, s.call("GET", "/api/servers/1", "")); !got.KeyChanged {
		t.Fatalf("changed key = %+v, want changed", got)
	}
	if got := decode[keyState](t, s.call("GET", "/api/servers/2", "")); got.KeyChanged {
		t.Fatal("a server that doesn't build reports a changed key")
	}
	if w := s.call("POST", "/api/servers/1/host-key/accept", ""); w.Code != 204 {
		t.Fatalf("accept: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM servers WHERE ssh_host_key IS NOT NULL`); n != 0 {
		t.Fatal("host key still pinned")
	}
	if got := decode[keyState](t, s.call("GET", "/api/servers/1", "")); got.KeyChanged {
		t.Fatal("an accepted key still reads changed")
	}
	if e := s.newestEvent(t); e.action != "server.host_key_accepted" {
		t.Fatalf("event = %+v", e)
	}
	if w := s.call("POST", "/api/servers/99/host-key/accept", ""); w.Code != 404 {
		t.Fatalf("missing server: %d", w.Code)
	}
}

func TestBuildKeyNeverReturnsPrivate(t *testing.T) {
	s := rolesServer(t, testVault(t))
	w := s.call("GET", "/api/build-key", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatal("the response holds the private key")
	}
	key := decode[struct {
		PublicKey string `json:"public_key"`
	}](t, w)
	if !strings.HasPrefix(key.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("public_key = %q", key.PublicKey)
	}
	if again := decode[struct {
		PublicKey string `json:"public_key"`
	}](t, s.call("GET", "/api/build-key", "")); again.PublicKey != key.PublicKey {
		t.Fatal("the key changed between calls")
	}
	if strings.Contains(s.logs.String(), "PRIVATE KEY") {
		t.Fatal("the private key was logged")
	}
	if n := s.count(t, `SELECT count(*) FROM events WHERE details LIKE '%PRIVATE%'`); n != 0 {
		t.Fatal("the private key is in an event")
	}
}

func TestBuildKeyNeedsTheSecretsKey(t *testing.T) {
	s := rolesServer(t, nil)
	w := s.call("GET", "/api/build-key", "")
	if w.Code != 422 || !strings.Contains(w.Body.String(), noSecretsKey) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
