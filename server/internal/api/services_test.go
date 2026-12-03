package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
)

// headGit answers one head for every branch.
type headGit struct {
	fakeRepos
	sha string
	err error // HeadSHA's answer, when set
}

func (h *headGit) HeadSHA(context.Context, githost.Repo) (string, error) { return h.sha, h.err }
func (h *headGit) Commits(context.Context, githost.Repo, string, int) ([]githost.Commit, error) {
	return []githost.Commit{{SHA: h.sha, Message: "first\n\nbody"}}, nil
}

func servicesServer(t *testing.T) (*testServer, string, *time.Time) {
	t.Helper()
	s, cookie, now := githubServer(t)
	s.deps.Git = &headGit{sha: "abc1234"}
	s.handler = NewHandler(s.deps)
	return s, cookie, now
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

// newService makes a project and a repo service in it, and returns the
// service's id.
func newService(t *testing.T, s *testServer, cookie string) int64 {
	t.Helper()
	w := s.do("POST", "/api/projects", `{"name":"shop"}`, cookie)
	if w.Code != 201 {
		t.Fatalf("project: %d %s", w.Code, w.Body)
	}
	p := decode[Project](t, w.Body.Bytes())
	w = s.do("POST", "/api/projects/"+strconv.FormatInt(p.Id, 10)+"/services",
		`{"name":"web","source":{"kind":"repo","repo":"bigint/shop","branch":"main","installation_id":7}}`, cookie)
	if w.Code != 201 {
		t.Fatalf("service: %d %s", w.Code, w.Body)
	}
	return decode[ServiceCreated](t, w.Body.Bytes()).Id
}

func TestCreateServiceQueuesTheHead(t *testing.T) {
	s, cookie, _ := servicesServer(t)
	id := newService(t, s, cookie)
	w := s.do("GET", "/api/services/"+strconv.FormatInt(id, 10)+"/deployments", "", cookie)
	ds := decode[DeploymentList](t, w.Body.Bytes()).Deployments
	if len(ds) != 1 || ds[0].CommitSha != "abc1234" || ds[0].CommitMessage != "first" || ds[0].Status != "queued" || ds[0].Actor == nil {
		t.Fatalf("deployments = %s", w.Body)
	}
	w = s.do("POST", "/api/projects/1/services", `{"name":"Bad Name","source":{"kind":"repo"}}`, cookie)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "repository is required") {
		t.Fatalf("bad service: %d %s", w.Code, w.Body)
	}
}

func TestDraftAndPendingChanges(t *testing.T) {
	s, cookie, _ := servicesServer(t)
	id := strconv.FormatInt(newService(t, s, cookie), 10)
	svc := decode[ServiceDetail](t, s.do("GET", "/api/services/"+id, "", cookie).Body.Bytes())
	svc.Settings.Port = 3000
	health := "/up"
	svc.Settings.HealthPath = &health
	draft, _ := json.Marshal(DraftInput{Settings: svc.Settings})
	if w := s.do("PATCH", "/api/services/"+id+"/draft", string(draft), cookie); w.Code != 204 {
		t.Fatalf("draft: %d %s", w.Code, w.Body)
	}
	svc = decode[ServiceDetail](t, s.do("GET", "/api/services/"+id, "", cookie).Body.Bytes())
	if svc.Draft == nil || svc.Draft.Port != 3000 || svc.PendingChanges != 2 || svc.Settings.Port != 8080 {
		t.Fatalf("service = %+v", svc)
	}
	svc.Settings.Port = 0
	draft, _ = json.Marshal(DraftInput{Settings: svc.Settings})
	if w := s.do("PATCH", "/api/services/"+id+"/draft", string(draft), cookie); w.Code != 422 {
		t.Fatalf("a bad draft: %d %s", w.Code, w.Body)
	}
}

func TestVariablesNeverInEvents(t *testing.T) {
	s, cookie, now := servicesServer(t)
	id := strconv.FormatInt(newService(t, s, cookie), 10)
	*now = now.Add(time.Minute)
	const secret = "hunter2-very-secret"
	if w := s.do("PUT", "/api/services/"+id+"/variables", `{"vars":{"DATABASE_PASSWORD":"`+secret+`"}}`, cookie); w.Code != 204 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	w := s.do("GET", "/api/services/"+id+"/variables", "", cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), secret) {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	if w := s.do("POST", "/api/services/"+id+"/apply", "", cookie); w.Code != 201 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	rows, err := s.deps.Store.ReadDB().Query(`SELECT action, details FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var sawChange bool
	for rows.Next() {
		var action, raw string
		if err := rows.Scan(&action, &raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, secret) {
			t.Fatalf("event %s holds the value: %s", action, raw)
		}
		if action == "variables.changed" && strings.Contains(raw, "DATABASE_PASSWORD") {
			sawChange = true
		}
	}
	if !sawChange {
		t.Fatal("no variables.changed event naming the variable")
	}
}

func TestBuildLogNamesItsDeployment(t *testing.T) {
	s, cookie, _ := servicesServer(t)
	id := newService(t, s, cookie)
	ds := decode[DeploymentList](t, s.do("GET", "/api/services/"+strconv.FormatInt(id, 10)+"/deployments", "", cookie).Body.Bytes()).Deployments
	w := s.do("GET", "/api/deployments/"+strconv.FormatInt(ds[0].Id, 10)+"/build-log", "", cookie)
	if w.Code != 200 {
		t.Fatalf("build log: %d %s", w.Code, w.Body)
	}
	log := decode[BuildLog](t, w.Body.Bytes())
	if log.Status != "queued" || log.Deployment.Id != ds[0].Id || log.Deployment.ServiceId != id || log.Deployment.CommitSha != "abc1234" || log.Deployment.Actor == nil {
		t.Fatalf("build log = %s", w.Body)
	}
	if w := s.do("GET", "/api/deployments/999/build-log", "", cookie); w.Code != 404 {
		t.Fatalf("no deployment: %d %s", w.Code, w.Body)
	}
}

// activate says the service's first deployment built image and runs.
func activate(t *testing.T, s *testServer, cookie string, id int64, image string) {
	t.Helper()
	ds := decode[DeploymentList](t, s.do("GET", "/api/services/"+strconv.FormatInt(id, 10)+"/deployments", "", cookie).Body.Bytes()).Deployments
	if err := s.deps.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE deployments SET status = 'active', image = ? WHERE id = ?`, image, ds[len(ds)-1].Id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func lastHead(t *testing.T, s *testServer, id int64) string {
	t.Helper()
	var head string
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT last_head FROM services WHERE id = ?`, id).Scan(&head); err != nil {
		t.Fatal(err)
	}
	return head
}

// stage saves the service's settings, changed by change, as its draft.
func stage(t *testing.T, s *testServer, cookie, id string, change func(*ServiceSettings)) {
	t.Helper()
	svc := decode[ServiceDetail](t, s.do("GET", "/api/services/"+id, "", cookie).Body.Bytes())
	change(&svc.Settings)
	draft, _ := json.Marshal(DraftInput{Settings: svc.Settings})
	if w := s.do("PATCH", "/api/services/"+id+"/draft", string(draft), cookie); w.Code != 204 {
		t.Fatalf("draft: %d %s", w.Code, w.Body)
	}
}

func TestApplyNewBranchBuildsItsHead(t *testing.T) {
	s, cookie, now := servicesServer(t)
	n := newService(t, s, cookie)
	id := strconv.FormatInt(n, 10)
	activate(t, s, cookie, n, "reg/1-1:d1@sha256:a")
	s.deps.Git.(*headGit).sha = "def5678"
	*now = now.Add(time.Minute)
	branch := "next"
	stage(t, s, cookie, id, func(st *ServiceSettings) { st.Source.Branch = &branch })
	w := s.do("POST", "/api/services/"+id+"/apply", "", cookie)
	if w.Code != 201 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	if d := decode[Deployment](t, w.Body.Bytes()); d.CommitSha != "def5678" || d.Status != "queued" {
		t.Fatalf("deployment = %s", w.Body)
	}
	if h := lastHead(t, s, n); h != "def5678" {
		t.Fatalf("last head = %q", h)
	}
}

func TestApplyUnreadableBranch409(t *testing.T) {
	s, cookie, now := servicesServer(t)
	n := newService(t, s, cookie)
	id := strconv.FormatInt(n, 10)
	activate(t, s, cookie, n, "reg/1-1:d1@sha256:a")
	s.deps.Git.(*headGit).err = &githost.Error{Message: "GitHub can't find bigint/shop's branch next."}
	*now = now.Add(time.Minute)
	branch := "next"
	stage(t, s, cookie, id, func(st *ServiceSettings) { st.Source.Branch = &branch })
	w := s.do("POST", "/api/services/"+id+"/apply", "", cookie)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "branch next") {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	svc := decode[ServiceDetail](t, s.do("GET", "/api/services/"+id, "", cookie).Body.Bytes())
	if svc.Draft == nil || lastHead(t, s, n) != "abc1234" {
		t.Fatalf("service = %+v, last head %q", svc, lastHead(t, s, n))
	}
}

// autoDeploy pauses or resumes the service's auto-deploy.
func autoDeploy(t *testing.T, s *testServer, cookie, id string, paused bool) {
	t.Helper()
	if w := s.do("POST", "/api/services/"+id+"/auto-deploy", `{"paused":`+strconv.FormatBool(paused)+`}`, cookie); w.Code != 204 {
		t.Fatalf("auto-deploy: %d %s", w.Code, w.Body)
	}
}

func TestTurnBackOnBuildsANewHead(t *testing.T) {
	s, cookie, now := servicesServer(t)
	n := newService(t, s, cookie)
	id := strconv.FormatInt(n, 10)
	activate(t, s, cookie, n, "reg/1-1:d1@sha256:a")
	autoDeploy(t, s, cookie, id, true)
	s.deps.Git.(*headGit).sha = "def5678"
	*now = now.Add(time.Minute)
	autoDeploy(t, s, cookie, id, false)
	ds := decode[DeploymentList](t, s.do("GET", "/api/services/"+id+"/deployments", "", cookie).Body.Bytes()).Deployments
	if len(ds) != 2 || ds[0].CommitSha != "def5678" || ds[0].Status != "queued" || ds[0].Actor == nil {
		t.Fatalf("deployments = %+v", ds)
	}
	svc := decode[ServiceDetail](t, s.do("GET", "/api/services/"+id, "", cookie).Body.Bytes())
	if svc.AutoDeployPaused || lastHead(t, s, n) != "def5678" {
		t.Fatalf("service = %+v, last head %q", svc, lastHead(t, s, n))
	}
}

func TestTurnBackOnAtTheActiveHeadBuildsNothing(t *testing.T) {
	s, cookie, now := servicesServer(t)
	n := newService(t, s, cookie)
	id := strconv.FormatInt(n, 10)
	activate(t, s, cookie, n, "reg/1-1:d1@sha256:a")
	autoDeploy(t, s, cookie, id, true)
	*now = now.Add(time.Minute)
	autoDeploy(t, s, cookie, id, false)
	if ds := decode[DeploymentList](t, s.do("GET", "/api/services/"+id+"/deployments", "", cookie).Body.Bytes()).Deployments; len(ds) != 1 {
		t.Fatalf("deployments = %+v", ds)
	}
}
