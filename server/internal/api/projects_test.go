package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// clock is the time the projects tests run at: just after the v0.1-synced
// database was written.
var clock = time.Date(2026, 12, 1, 14, 24, 0, 0, time.UTC)

const (
	infraSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	// infraID is the project id in the v0.1-synced database.
	infraID = 1
)

type syncCall struct {
	id    int64
	force bool
}

// recordingSyncs stands in for the scheduler.
type recordingSyncs struct {
	mu    sync.Mutex
	calls []syncCall
}

func (r *recordingSyncs) SyncLater(id int64, force bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, syncCall{id, force})
}

func (r *recordingSyncs) seen() []syncCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]syncCall(nil), r.calls...)
}

type projectsServer struct {
	*testServer
	syncs  *recordingSyncs
	cookie string
	now    *time.Time
}

// newProjectsServer is the test server over st, with a recording scheduler, a
// GitHub host for links and a clock that tests may move. Its cookie is Ada's.
func newProjectsServer(t *testing.T, st *store.Store) *projectsServer {
	t.Helper()
	s := newServer(t)
	now := clock
	syncs := &recordingSyncs{}
	s.deps.Store = st
	s.deps.Auth = auth.NewService(st, s.deps.Config.SecretKeyBase, time.Now)
	s.deps.Syncs = syncs
	s.deps.Git = githost.NewGitHub(githost.Config{}, time.Now)
	s.deps.KajiVersion = "v0.3.0"
	s.deps.Now = func() time.Time { return now }
	s.handler = NewHandler(s.deps)

	ctx := context.Background()
	has, err := s.deps.Auth.HasUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ps := &projectsServer{testServer: s, syncs: syncs, now: &now}
	if !has {
		w := s.do("POST", "/api/first_run", firstRunBody(), "")
		if w.Code != 201 {
			t.Fatalf("first run: %d %s", w.Code, w.Body)
		}
		ps.cookie = sessionCookie(t, w).Value
		return ps
	}
	sess, err := s.deps.Auth.StartSession(ctx, adaID(t, st), "192.0.2.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	ps.cookie = s.deps.Signer.Sign(sess.ID)
	return ps
}

func adaID(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var id int64
	if err := st.ReadDB().QueryRow(`SELECT id FROM users WHERE email_address = ?`, testEmail).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (s *projectsServer) call(method, path, body string) *httptest.ResponseRecorder {
	return s.do(method, path, body, s.cookie)
}

func (s *projectsServer) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	err := s.deps.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(query, args...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (s *projectsServer) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.deps.Store.ReadDB().QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type eventRow struct {
	action, summary    string
	subjectType        sql.NullString
	subjectID, actorID sql.NullInt64
}

func (s *projectsServer) newestEvent(t *testing.T) eventRow {
	t.Helper()
	var e eventRow
	err := s.deps.Store.ReadDB().QueryRow(
		`SELECT action, json_extract(details, '$.summary'), subject_type, subject_id, actor_id FROM events ORDER BY id DESC LIMIT 1`,
	).Scan(&e.action, &e.summary, &e.subjectType, &e.subjectID, &e.actorID)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

const homelab = `{"name":"Homelab","repo_full_name":"example/homelab","default_branch":"main","installation_id":7,"config_globs":["apps/*.yml, config/deploy*.yml"],"direct_commits":false}`

// omit, as a value in projectBody's overrides, leaves the key out of the body.
type omit struct{}

// projectBody is a valid body with the given fields replaced; nil is JSON null.
func projectBody(t *testing.T, over map[string]any) string {
	t.Helper()
	body := map[string]any{
		"name": "Homelab", "repo_full_name": "example/homelab", "default_branch": "main",
		"installation_id": 7, "config_globs": []string{"config/deploy*.yml"}, "direct_commits": false,
	}
	for k, v := range over {
		if _, ok := v.(omit); ok {
			delete(body, k)
		} else {
			body[k] = v
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	return v
}

func TestCreateProjectSyncsIt(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))

	w := s.call("POST", "/api/projects", homelab)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	id := decode[struct{ ID int64 }](t, w).ID
	if id == 0 {
		t.Fatalf("no id in %s", w.Body)
	}

	var globs, host string
	var installation int64
	var created string
	err := s.deps.Store.ReadDB().QueryRow(`SELECT config_globs, git_host, installation_id, created_at FROM projects WHERE id = ?`, id).
		Scan(&globs, &host, &installation, &created)
	if err != nil {
		t.Fatal(err)
	}
	if globs != `["apps/*.yml","config/deploy*.yml"]` || host != "github" || installation != 7 || created != "2026-12-01 14:24:00.000000" {
		t.Errorf("row: globs %s host %s installation %d created %s", globs, host, installation, created)
	}
	if got := s.syncs.seen(); len(got) != 1 || got[0] != (syncCall{id, false}) {
		t.Errorf("syncs: %v", got)
	}
	e := s.newestEvent(t)
	if e.action != "project.created" || e.subjectType.String != "Project" || e.subjectID.Int64 != id ||
		e.actorID.Int64 != adaID(t, s.deps.Store) || e.summary != "Added example/homelab" {
		t.Errorf("event: %+v", e)
	}
}

func TestCreateProjectValidates(t *testing.T) {
	blank := `["can't be blank"]`
	form := `["must look like owner/name"]`
	cases := []struct {
		name string
		over map[string]any
		want string
	}{
		{"blank name", map[string]any{"name": " "}, `{"name":` + blank + `}`},
		{"blank branch", map[string]any{"default_branch": ""}, `{"default_branch":` + blank + `}`},
		{"blank repository", map[string]any{"repo_full_name": ""}, `{"repo_full_name":["can't be blank","must look like owner/name"]}`},
		{"repository with no owner", map[string]any{"repo_full_name": "homelab"}, `{"repo_full_name":` + form + `}`},
		{"repository with a space", map[string]any{"repo_full_name": "example/home lab"}, `{"repo_full_name":` + form + `}`},
		{"repository with a path", map[string]any{"repo_full_name": "example/home/lab"}, `{"repo_full_name":` + form + `}`},
		{"no globs", map[string]any{"config_globs": []string{}}, `{"config_globs":` + blank + `}`},
		{"only separators", map[string]any{"config_globs": []string{" , ,"}}, `{"config_globs":` + blank + `}`},
		{"repository named ..", map[string]any{"repo_full_name": "example/.."}, `{"repo_full_name":` + form + `}`},
		{"repository named .", map[string]any{"repo_full_name": "example/."}, `{"repo_full_name":` + form + `}`},
		{"owner ..", map[string]any{"repo_full_name": "../homelab"}, `{"repo_full_name":` + form + `}`},
		{"owner .", map[string]any{"repo_full_name": "./homelab"}, `{"repo_full_name":` + form + `}`},
		{"too many globs", map[string]any{"config_globs": numbered(101)}, `{"config_globs":["has too many globs (maximum is 100)"]}`},
		{"too many globs once split", map[string]any{"config_globs": []string{
			strings.Join(short("a", 51), ","), strings.Join(short("b", 51), " "),
		}}, `{"config_globs":["has too many globs (maximum is 100)"]}`},
		{"a long glob", map[string]any{"config_globs": []string{strings.Repeat("a", 256)}}, `{"config_globs":["has a glob longer than 255 bytes"]}`},
		{"a glob of many braces", map[string]any{"config_globs": []string{"deploy/{{{{{{{{{x}}}}}}}}}.yml"}}, `{"config_globs":["has a glob with more than 8 braces"]}`},
		{"globs and a name", map[string]any{"config_globs": numbered(101), "name": ""}, `{"config_globs":["has too many globs (maximum is 100)"],"name":` + blank + `}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newProjectsServer(t, storetest.NewMigrated(t))
			events := s.count(t, `SELECT count(*) FROM events`)
			w := s.call("POST", "/api/projects", projectBody(t, c.over))
			if w.Code != 422 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if got, want := strings.TrimSpace(w.Body.String()), `{"errors":`+c.want+`}`; got != want {
				t.Errorf("got %s, want %s", got, want)
			}
			if n := s.count(t, `SELECT count(*) FROM projects`); n != 0 {
				t.Errorf("%d projects", n)
			}
			if n := s.count(t, `SELECT count(*) FROM events`); n != events {
				t.Errorf("%d events, had %d", n, events)
			}
			if got := s.syncs.seen(); len(got) != 0 {
				t.Errorf("syncs: %v", got)
			}
		})
	}

	t.Run("empty body", func(t *testing.T) {
		s := newProjectsServer(t, storetest.NewMigrated(t))
		w := s.call("POST", "/api/projects", `{}`)
		want := `{"errors":{"config_globs":["is required"],"default_branch":["is required"],"direct_commits":["is required"],"installation_id":["is required"],"name":["is required"],"repo_full_name":["is required"]}}`
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	})

	t.Run("not JSON", func(t *testing.T) {
		s := newProjectsServer(t, storetest.NewMigrated(t))
		if w := s.call("POST", "/api/projects", `not json`); w.Code != 400 {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	})
}

// numbered is n globs, deploy/0.yml onwards.
func numbered(n int) []string {
	globs := make([]string, n)
	for i := range globs {
		globs[i] = fmt.Sprintf("deploy/%d.yml", i)
	}
	return globs
}

// short is n globs of a few bytes each: a0, a1 and onwards for "a".
func short(prefix string, n int) []string {
	globs := make([]string, n)
	for i := range globs {
		globs[i] = prefix + strconv.Itoa(i)
	}
	return globs
}

func TestConfigGlobsAtTheirLimits(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	globs := append(numbered(98), "deploy/"+strings.Repeat("a", 248), "deploy/{{{{{{{{x}}}}}}}}.yml")
	if w := s.call("POST", "/api/projects", projectBody(t, map[string]any{"config_globs": globs})); w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var stored store.Strings
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT config_globs FROM projects`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) != 100 {
		t.Errorf("%d globs stored, want 100", len(stored))
	}
}

func TestRepositoryIsUniqueWithoutCase(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	w := s.call("POST", "/api/projects", projectBody(t, map[string]any{"repo_full_name": "example/infra"}))
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	id := decode[struct{ ID int64 }](t, w).ID

	w = s.call("POST", "/api/projects", projectBody(t, map[string]any{"name": "Again", "repo_full_name": "Example/Infra"}))
	want := `{"errors":{"repo_full_name":["has already been taken"]}}`
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("create: %d %s", w.Code, w.Body)
	}

	w = s.call("PUT", "/api/projects/"+strconv.FormatInt(id, 10), projectBody(t, map[string]any{"repo_full_name": "EXAMPLE/infra"}))
	if w.Code != 200 {
		t.Errorf("update to its own name: %d %s", w.Code, w.Body)
	}

	// Another project may not take the name in other letters either.
	w = s.call("POST", "/api/projects", projectBody(t, map[string]any{"name": "Acme", "repo_full_name": "acme/infra"}))
	other := decode[struct{ ID int64 }](t, w).ID
	w = s.call("PUT", "/api/projects/"+strconv.FormatInt(other, 10), projectBody(t, map[string]any{"name": "Acme", "repo_full_name": "acme/Infra"}))
	if w.Code != 200 {
		t.Errorf("acme/Infra on its own project: %d %s", w.Code, w.Body)
	}
	w = s.call("POST", "/api/projects", projectBody(t, map[string]any{"name": "Third", "repo_full_name": "acme/INFRA"}))
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("create acme/INFRA: %d %s", w.Code, w.Body)
	}
	w = s.call("PUT", "/api/projects/"+strconv.FormatInt(id, 10), projectBody(t, map[string]any{"repo_full_name": "acme/infra"}))
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("update to acme/infra: %d %s", w.Code, w.Body)
	}
}

func TestUpdateResyncsOnlyWhenWhatSyncReadsChanged(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	w := s.call("POST", "/api/projects", projectBody(t, nil))
	id := decode[struct{ ID int64 }](t, w).ID
	path := "/api/projects/" + strconv.FormatInt(id, 10)
	events := s.count(t, `SELECT count(*) FROM events`)

	w = s.call("PUT", path, projectBody(t, map[string]any{"config_globs": []string{"deploy/blog.yml"}}))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"resync":true}` {
		t.Fatalf("globs: %d %s", w.Code, w.Body)
	}
	if got := s.syncs.seen(); len(got) != 2 || got[1] != (syncCall{id, true}) {
		t.Errorf("syncs after globs: %v", got)
	}
	if e := s.newestEvent(t); e.action != "project.updated" || e.summary != "Updated example/homelab" ||
		e.subjectID.Int64 != id || e.subjectType.String != "Project" {
		t.Errorf("event: %+v", e)
	}

	w = s.call("PUT", path, projectBody(t, map[string]any{"config_globs": []string{"deploy/blog.yml"}, "name": "Home lab"}))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"resync":false}` {
		t.Fatalf("name: %d %s", w.Code, w.Body)
	}
	if got := s.syncs.seen(); len(got) != 2 {
		t.Errorf("syncs after name: %v", got)
	}
	if n := s.count(t, `SELECT count(*) FROM events`); n != events+2 {
		t.Errorf("%d events, want %d", n, events+2)
	}
	if e := s.newestEvent(t); e.action != "project.updated" {
		t.Errorf("event: %+v", e)
	}

	// A branch or installation change resyncs too; so does dropping the installation.
	for _, over := range []map[string]any{{"default_branch": "trunk"}, {"default_branch": "trunk", "installation_id": nil}} {
		over["config_globs"] = []string{"deploy/blog.yml"}
		if w = s.call("PUT", path, projectBody(t, over)); strings.TrimSpace(w.Body.String()) != `{"resync":true}` {
			t.Errorf("%v: %d %s", over, w.Code, w.Body)
		}
	}
	var installation sql.NullInt64
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT installation_id FROM projects WHERE id = ?`, id).Scan(&installation); err != nil {
		t.Fatal(err)
	}
	if installation.Valid {
		t.Errorf("installation_id %d, want NULL", installation.Int64)
	}
}

func TestInstallationThatIsNotPositiveIsStoredNull(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	for _, v := range []any{0, -3, nil} {
		w := s.call("POST", "/api/projects", projectBody(t, map[string]any{"installation_id": v, "repo_full_name": "example/r" + strconv.Itoa(s.count(t, `SELECT count(*) FROM projects`))}))
		if w.Code != 201 {
			t.Fatalf("%v: %d %s", v, w.Code, w.Body)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM projects WHERE installation_id IS NULL`); n != 3 {
		t.Errorf("%d projects with NULL installation_id, want 3", n)
	}
}

func TestDeleteRemovesTheProjectAndNamesItInActivity(t *testing.T) {
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	s.exec(t, `INSERT INTO placements (server_id, app_id, container_id, name, kind, observed_at) VALUES (1, 3, 'c1', 'web', 'app', '2026-12-01 14:00:00.000000')`)

	w := s.call("DELETE", "/api/projects/1", "")
	if w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, table := range []string{"projects", "apps", "releases", "deploys", "assignments", "secret_names"} {
		if n := s.count(t, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM placements WHERE app_id IS NULL`); n != 1 {
		t.Errorf("%d placements with no app, want 1", n)
	}
	if n := s.count(t, `SELECT count(*) FROM servers`); n != 5 {
		t.Errorf("%d servers, want 5", n)
	}
	e := s.newestEvent(t)
	if e.action != "project.removed" || e.summary != "Removed example/infra" || e.subjectType.Valid || e.subjectID.Valid ||
		e.actorID.Int64 != adaID(t, s.deps.Store) {
		t.Errorf("event: %+v", e)
	}
	if w = s.call("GET", "/api/projects/1", ""); w.Code != 404 {
		t.Errorf("GET after delete: %d", w.Code)
	}
}

func TestSyncNowIsForced(t *testing.T) {
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	events := s.count(t, `SELECT count(*) FROM events`)

	w := s.call("POST", "/api/projects/1/sync", "")
	if w.Code != 202 || strings.TrimSpace(w.Body.String()) != `{"repo_full_name":"example/infra"}` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := s.syncs.seen(); len(got) != 1 || got[0] != (syncCall{infraID, true}) {
		t.Errorf("syncs: %v", got)
	}
	if n := s.count(t, `SELECT count(*) FROM events`); n != events {
		t.Errorf("%d events, had %d", n, events)
	}
}

type summaryJSON struct {
	ID                int64
	Name              string
	RepoFullName      string  `json:"repo_full_name"`
	RepoURL           string  `json:"repo_url"`
	AppsCount         int     `json:"apps_count"`
	LastSyncedSha     *string `json:"last_synced_sha"`
	SyncedAt          *string `json:"synced_at"`
	CheckedAt         *string `json:"checked_at"`
	SyncError         *string `json:"sync_error"`
	Unsynced          bool
	ConfigErrorsCount int `json:"config_errors_count"`
}

func list(t *testing.T, s *projectsServer) []summaryJSON {
	t.Helper()
	w := s.call("GET", "/api/projects", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return decode[struct{ Projects []summaryJSON }](t, w).Projects
}

func TestListProjects(t *testing.T) {
	t.Run("ordered by name, and unsynced after two minutes", func(t *testing.T) {
		s := newProjectsServer(t, storetest.NewMigrated(t))
		for _, name := range []string{"Zed", "alpha", "Mid"} {
			s.call("POST", "/api/projects", projectBody(t, map[string]any{"name": name, "repo_full_name": "example/" + name}))
		}
		got := list(t, s)
		if len(got) != 3 || got[0].Name != "Mid" || got[1].Name != "Zed" || got[2].Name != "alpha" {
			t.Fatalf("order: %+v", got)
		}
		if got[0].Unsynced || got[0].AppsCount != 0 || got[0].SyncedAt != nil || got[0].LastSyncedSha != nil {
			t.Errorf("new project: %+v", got[0])
		}

		s.exec(t, `UPDATE projects SET checked_at = ? WHERE name = 'Mid'`, clock.Add(-2*time.Minute).Format(store.Layout))
		if list(t, s)[0].Unsynced {
			t.Error("checked 2 minutes ago is unsynced")
		}
		s.exec(t, `UPDATE projects SET checked_at = ? WHERE name = 'Mid'`, clock.Add(-2*time.Minute-time.Second).Format(store.Layout))
		if !list(t, s)[0].Unsynced {
			t.Error("checked 2 minutes and 1 second ago is not unsynced")
		}
	})

	t.Run("from v0.1", func(t *testing.T) {
		s := newProjectsServer(t, storetest.NewFromV01Synced(t))
		// Migration 0002 clears the sha to force a resync; this is about the shape read.
		s.exec(t, `UPDATE projects SET last_synced_sha = ?`, infraSHA)
		got := list(t, s)
		if len(got) != 1 {
			t.Fatalf("%+v", got)
		}
		p := got[0]
		if p.AppsCount != 4 || p.ConfigErrorsCount != 1 || p.RepoURL != "https://github.com/example/infra" || p.Unsynced ||
			p.LastSyncedSha == nil || *p.LastSyncedSha != infraSHA || p.SyncedAt == nil || p.CheckedAt == nil || p.SyncError != nil ||
			!strings.HasSuffix(*p.CheckedAt, "Z") {
			t.Errorf("%+v", p)
		}

		s.exec(t, `UPDATE apps SET kind = 'accessories' WHERE id = 1`)
		if n := list(t, s)[0].AppsCount; n != 3 {
			t.Errorf("apps_count %d, want 3", n)
		}
	})
}

func TestShowProject(t *testing.T) {
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	s.exec(t, `UPDATE projects SET last_synced_sha = ?`, infraSHA)
	w := s.call("GET", "/api/projects/1", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	p := decode[struct {
		summaryJSON
		DefaultBranch       string   `json:"default_branch"`
		InstallationID      *int64   `json:"installation_id"`
		ConfigGlobs         []string `json:"config_globs"`
		DirectCommits       bool     `json:"direct_commits"`
		LastSyncedCommitURL *string  `json:"last_synced_commit_url"`
		KajiVersion         string   `json:"kaji_version"`
		ConfigErrors        []struct {
			File    *string
			Line    *int
			Message string
			URL     *string
		} `json:"config_errors"`
		Apps []struct {
			ID           int64
			Name         string
			Service      string
			Destination  string
			ConfigPath   string `json:"config_path"`
			ServersCount int    `json:"servers_count"`
			Hostnames    []string
		}
	}](t, w)

	if p.DefaultBranch != "main" || p.InstallationID == nil || *p.InstallationID != 1 || len(p.ConfigGlobs) != 1 || p.ConfigGlobs[0] != "deploy/*.yml" ||
		p.DirectCommits || p.KajiVersion != "v0.3.0" || p.AppsCount != 4 {
		t.Errorf("settings: %+v", p)
	}
	if p.LastSyncedCommitURL == nil || *p.LastSyncedCommitURL != "https://github.com/example/infra/commit/"+infraSHA {
		t.Errorf("commit url: %v", p.LastSyncedCommitURL)
	}

	var names []string
	for _, a := range p.Apps {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "api,blog,web · production,web · staging" {
		t.Fatalf("apps: %v", names)
	}
	prod := p.Apps[2]
	if prod.ServersCount != 3 || prod.Destination != "production" || prod.Service != "web" || prod.ConfigPath != "deploy/web.yml" ||
		len(prod.Hostnames) != 1 || prod.Hostnames[0] != "shop.example.com" {
		t.Errorf("web · production: %+v", prod)
	}
	if blog := p.Apps[1]; blog.Destination != "" || blog.ServersCount != 1 {
		t.Errorf("blog: %+v", blog)
	}

	if len(p.ConfigErrors) != 1 {
		t.Fatalf("config errors: %+v", p.ConfigErrors)
	}
	e := p.ConfigErrors[0]
	if e.File == nil || *e.File != "deploy/broken.yml" || e.Line == nil || *e.Line != 6 || e.Message != "servers/web/hosts: should be an array" ||
		e.URL == nil || *e.URL != "https://github.com/example/infra/blob/"+infraSHA+"/deploy/broken.yml#L6" {
		t.Errorf("config error: %+v", e)
	}

	// An error with no file has no link; with no sync yet, a link is to the branch.
	s.exec(t, `UPDATE projects SET config_errors = '[{"class":"X","message":"boom","file":null,"line":null}]', last_synced_sha = NULL WHERE id = 1`)
	body := s.call("GET", "/api/projects/1", "").Body.String()
	for _, want := range []string{`"url":null`, `"file":null`, `"line":null`, `"last_synced_commit_url":null`, `"last_synced_sha":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s lacks %s", body, want)
		}
	}
	s.exec(t, `UPDATE projects SET config_errors = '[{"class":"X","message":"boom","file":"a.yml","line":null}]' WHERE id = 1`)
	if body = s.call("GET", "/api/projects/1", "").Body.String(); !strings.Contains(body, `"url":"https://github.com/example/infra/blob/main/a.yml"`) {
		t.Errorf("branch link: %s", body)
	}
}

func TestProjectNotFound(t *testing.T) {
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/projects/999", ""},
		{"PUT", "/api/projects/999", projectBody(t, nil)},
		{"DELETE", "/api/projects/999", ""},
		{"POST", "/api/projects/999/sync", ""},
	} {
		w := s.call(c.method, c.path, c.body)
		if w.Code != 404 || strings.TrimSpace(w.Body.String()) != `{"error":"Not found."}` {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	if got := s.syncs.seen(); len(got) != 0 {
		t.Errorf("syncs: %v", got)
	}
	for _, c := range []struct{ method, path string }{{"GET", "/api/projects/abc"}, {"DELETE", "/api/projects/abc"}, {"POST", "/api/projects/abc/sync"}} {
		if w := s.call(c.method, c.path, ""); w.Code != 400 {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	if w := s.call("PUT", "/api/projects/1", `not json`); w.Code != 400 {
		t.Errorf("PUT with a bad body: %d", w.Code)
	}
}

func TestProjectKeysAreAllRequired(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	w := s.call("POST", "/api/projects", projectBody(t, nil))
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	path := "/api/projects/" + strconv.FormatInt(decode[struct{ ID int64 }](t, w).ID, 10)
	events := s.count(t, `SELECT count(*) FROM events`)
	for _, key := range []string{"name", "repo_full_name", "default_branch", "installation_id", "config_globs", "direct_commits"} {
		body := projectBody(t, map[string]any{key: omit{}})
		want := `{"errors":{"` + key + `":["is required"]}}`
		for _, c := range []struct{ method, path string }{{"PUT", path}, {"POST", "/api/projects"}} {
			if w := s.call(c.method, c.path, body); w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
				t.Errorf("%s without %s: %d %s", c.method, key, w.Code, w.Body)
			}
		}
	}
	if n := s.count(t, `SELECT count(*) FROM projects WHERE installation_id = 7 AND direct_commits = 0`); n != 1 {
		t.Errorf("%d unchanged projects, want 1", n)
	}
	if n := s.count(t, `SELECT count(*) FROM projects`); n != 1 {
		t.Errorf("%d projects, want 1", n)
	}
	if n := s.count(t, `SELECT count(*) FROM events`); n != events {
		t.Errorf("%d events, want %d", n, events)
	}
}

func (s *projectsServer) deployMode(t *testing.T, id int64) string {
	t.Helper()
	var mode string
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT deploy_mode FROM projects WHERE id = ?`, id).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	return mode
}

func TestDeployModeNeedsSecretsKey(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	w := s.call("POST", "/api/projects", projectBody(t, nil))
	id := decode[struct{ ID int64 }](t, w).ID
	path := "/api/projects/" + strconv.FormatInt(id, 10)
	events := s.count(t, `SELECT count(*) FROM events`)

	w = s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "nodes"}))
	// A fragment the form's summary puts after the field's label.
	if w.Code != 422 || !strings.Contains(w.Body.String(), `"deploy_mode":["needs MERIDIAN_SECRETS_KEY set first"]`) {
		t.Fatalf("nodes without a key: %d %s", w.Code, w.Body)
	}
	if m := s.deployMode(t, id); m != "ci" {
		t.Errorf("deploy_mode = %q, want ci", m)
	}
	if n := s.count(t, `SELECT count(*) FROM events`); n != events {
		t.Errorf("%d events, want %d", n, events)
	}
}

func TestSwitchingDeployModeIsAnEvent(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	s.deps.Vault = testVault(t)
	s.handler = NewHandler(s.deps)
	w := s.call("POST", "/api/projects", projectBody(t, nil))
	id := decode[struct{ ID int64 }](t, w).ID
	path := "/api/projects/" + strconv.FormatInt(id, 10)

	if w = s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "bogus"})); w.Code != 422 {
		t.Errorf("bogus mode: %d %s", w.Code, w.Body)
	}
	w = s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "nodes"}))
	if w.Code != 200 {
		t.Fatalf("nodes: %d %s", w.Code, w.Body)
	}
	if m := s.deployMode(t, id); m != "nodes" {
		t.Errorf("deploy_mode = %q, want nodes", m)
	}
	if e := s.newestEvent(t); e.action != "project.deploy_mode" || e.summary != "Switched Homelab to deploying with nodes" || e.subjectID.Int64 != id {
		t.Errorf("event: %+v", e)
	}
	if got := decode[struct {
		DeployMode string `json:"deploy_mode"`
	}](t, s.call("GET", path, "")); got.DeployMode != "nodes" {
		t.Errorf("read deploy_mode = %q", got.DeployMode)
	}

	// The same mode again changes nothing.
	events := s.count(t, `SELECT count(*) FROM events WHERE action = 'project.deploy_mode'`)
	s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "nodes"}))
	if n := s.count(t, `SELECT count(*) FROM events WHERE action = 'project.deploy_mode'`); n != events {
		t.Errorf("%d mode events, want %d", n, events)
	}
	// Leaving the key out keeps the mode.
	s.call("PUT", path, projectBody(t, nil))
	if m := s.deployMode(t, id); m != "nodes" {
		t.Errorf("deploy_mode = %q after a body without it, want nodes", m)
	}

	// Back to CI is always allowed, key or not.
	s.deps.Vault = nil
	s.handler = NewHandler(s.deps)
	if w = s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "ci"})); w.Code != 200 {
		t.Fatalf("ci: %d %s", w.Code, w.Body)
	}
	if e := s.newestEvent(t); e.action != "project.deploy_mode" || e.summary != "Switched Homelab to deploying with CI" {
		t.Errorf("event: %+v", e)
	}
}

func TestNodesProjectRefusesMovingItsConfigs(t *testing.T) {
	s := newProjectsServer(t, storetest.NewMigrated(t))
	s.deps.Vault = testVault(t)
	s.handler = NewHandler(s.deps)
	id := decode[struct{ ID int64 }](t, s.call("POST", "/api/projects", projectBody(t, nil))).ID
	path := "/api/projects/" + strconv.FormatInt(id, 10)
	if w := s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "nodes"})); w.Code != 200 {
		t.Fatalf("nodes: %d %s", w.Code, w.Body)
	}

	const msg = "can't change while deploying with Meridian's servers; switch to CI first"
	for field, value := range map[string]any{
		"repo_full_name": "example/elsewhere",
		"default_branch": "release",
		"config_globs":   []string{"deploy/*.yml"},
	} {
		w := s.call("PUT", path, projectBody(t, map[string]any{field: value}))
		if want := `{"errors":{"` + field + `":["` + msg + `"]}}`; w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("%s on nodes: %d %s", field, w.Code, w.Body)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM projects WHERE repo_full_name = 'example/homelab' AND default_branch = 'main'`); n != 1 {
		t.Errorf("settings changed on a nodes project")
	}

	// Other settings still save, and the same globs written again are no change.
	if w := s.call("PUT", path, projectBody(t, map[string]any{"name": "Lab", "config_globs": []string{" config/deploy*.yml "}})); w.Code != 200 {
		t.Errorf("name on nodes: %d %s", w.Code, w.Body)
	}

	// Switching to CI in the same update may move them.
	w := s.call("PUT", path, projectBody(t, map[string]any{"deploy_mode": "ci", "config_globs": []string{"deploy/*.yml"}}))
	if w.Code != 200 {
		t.Fatalf("ci and globs: %d %s", w.Code, w.Body)
	}
	if m := s.deployMode(t, id); m != "ci" {
		t.Errorf("deploy_mode = %q, want ci", m)
	}
}
