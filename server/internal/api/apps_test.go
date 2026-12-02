package api

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type unitJSON struct {
	ServerID   int64   `json:"server_id"`
	Server     string  `json:"server"`
	Status     string  `json:"status"`
	Version    *string `json:"version"`
	ReportedAt *string `json:"reported_at"`
	Error      *string `json:"error"`
}

type appUnitsJSON struct {
	Units    []unitJSON `json:"units"`
	Problems []string   `json:"problems"`
}

func appUnits(t *testing.T, s *projectsServer) appUnitsJSON {
	t.Helper()
	w := s.call("GET", "/api/apps/3", "")
	if w.Code != 200 {
		t.Fatalf("get app: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"units":`) || !strings.Contains(w.Body.String(), `"problems":`) {
		t.Fatalf("units or problems missing: %s", w.Body)
	}
	return decode[appUnitsJSON](t, w)
}

// webConfigFiles is the kept config text of web · production, the way sync
// stores it.
func webConfigFiles(t *testing.T) string {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"web.yml", "web.production.yml"} {
		b, err := os.ReadFile("../../testdata/infra/deploy/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files["deploy/"+name] = string(b)
	}
	j, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	return string(j)
}

// App 3 is web · production, assigned to jobs-1 (server 4), web-1 (3) and
// web-2 (1). Its unit key is web-production.
func TestAppDetailUnits(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `INSERT INTO unit_reports (server_id, project_id, unit_key, version, fingerprint, status, error, reported_at) VALUES
		(3, 1, 'web-production', 'v42', 'f', 'succeeded', NULL, '2026-12-01 14:20:00'),
		(1, 1, 'web-production', 'v42', 'f', 'failed', 'pull access denied', '2026-12-01 14:21:00'),
		(1, 1, 'web-staging', 'v9', 'f', 'succeeded', NULL, '2026-12-01 14:21:00')`)

	got := appUnits(t, s)
	str := func(v string) *string { return &v }
	want := []unitJSON{
		{ServerID: 4, Server: "jobs-1.example.com", Status: "waiting"},
		{ServerID: 3, Server: "web-1.example.com", Status: "succeeded", Version: str("v42"), ReportedAt: str("2026-12-01T14:20:00Z")},
		{ServerID: 1, Server: "web-2.example.com", Status: "failed", Version: str("v42"), ReportedAt: str("2026-12-01T14:21:00Z"), Error: str("pull access denied")},
	}
	if !reflect.DeepEqual(got.Units, want) {
		t.Errorf("units:\n got %s\nwant %s", jsonOf(t, got.Units), jsonOf(t, want))
	}
}

func TestAppDetailUnitsEmptyForCI(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
	s.exec(t, `INSERT INTO unit_reports (server_id, project_id, unit_key, version, fingerprint, status, error, reported_at)
		VALUES (3, 1, 'web-production', 'v42', 'f', 'succeeded', NULL, '2026-12-01 14:20:00')`)
	got := appUnits(t, s)
	if len(got.Units) != 0 || len(got.Problems) != 0 {
		t.Errorf("ci project: units %+v problems %+v, want none", got.Units, got.Problems)
	}
}

func TestAppDetailProblems(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE apps SET config_files = ? WHERE id = 3`, webConfigFiles(t))

	// Every server misses the same secrets: each is named once.
	got := appUnits(t, s)
	want := []string{
		"Meridian has no value for RAILS_MASTER_KEY.",
		"Meridian has no value for REGISTRY_PASSWORD.",
	}
	if !reflect.DeepEqual(got.Problems, want) {
		t.Errorf("problems = %q, want %q", got.Problems, want)
	}

	// A config that does not load is one problem, not one per server.
	s.exec(t, `UPDATE apps SET config_files = '{}' WHERE id = 3`)
	got = appUnits(t, s)
	if len(got.Problems) != 1 || !strings.HasPrefix(got.Problems[0], "The config doesn't load: ") {
		t.Errorf("problems = %q, want one config error", got.Problems)
	}
}

func TestAppDetailProblemsWithoutAKey(t *testing.T) {
	s, _ := actionsServer(t, nil)
	got := appUnits(t, s)
	if want := []string{"Set MERIDIAN_SECRETS_KEY before deploying with nodes."}; !reflect.DeepEqual(got.Problems, want) {
		t.Errorf("problems = %q, want %q", got.Problems, want)
	}
	if len(got.Units) != 3 {
		t.Errorf("units = %+v, want one per assigned server", got.Units)
	}
}

func TestAppDetailProblemsNeverHoldAValue(t *testing.T) {
	v := testVault(t)
	s, _ := actionsServer(t, v)
	s.exec(t, `UPDATE apps SET config_files = ? WHERE id = 3`, webConfigFiles(t))
	if w := s.call("PUT", "/api/secrets/4", `{"value":"s3cret-master-key"}`); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	w := s.call("GET", "/api/apps/3", "")
	if strings.Contains(w.Body.String(), "s3cret-master-key") {
		t.Error("a secret's value is in the app's detail")
	}
	got := decode[appUnitsJSON](t, w)
	if want := []string{"Meridian has no value for REGISTRY_PASSWORD."}; !reflect.DeepEqual(got.Problems, want) {
		t.Errorf("problems = %q, want %q", got.Problems, want)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
