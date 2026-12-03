package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/builds"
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
	DeployMode string     `json:"deploy_mode"`
	Units      []unitJSON `json:"units"`
	Problems   []string   `json:"problems"`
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
	if got.DeployMode != "nodes" {
		t.Errorf("deploy_mode = %q, want nodes", got.DeployMode)
	}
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
	if got.DeployMode != "ci" {
		t.Errorf("deploy_mode = %q, want ci", got.DeployMode)
	}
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

// A nodes deploy never has a CI run: waiting for the servers is not "Not
// started by CI", and there is no run to link. A ci one still says so.
func TestNodesDeployIsNotWaitingForCI(t *testing.T) {
	for _, tc := range []struct{ mode, label string }{{"nodes", "Pending"}, {"ci", "Not started by CI"}} {
		s, _ := actionsServer(t, testVault(t))
		s.exec(t, `UPDATE projects SET deploy_mode = ? WHERE id = 1`, tc.mode)
		s.exec(t, `INSERT INTO deploys (app_id, kind, version, commit_sha, status, created_at, updated_at)
			VALUES (3, 'deploy', 'v43', 'dddddddddddddddddddddddddddddddddddddddd', 'pending', '2026-12-01 14:30:00', '2026-12-01 14:30:00')`)
		*s.now = clock.Add(time.Hour) // well past fleet.UnclaimedAfter
		got := decode[struct {
			CurrentDeploy struct {
				Version    string  `json:"version"`
				StateLabel string  `json:"state_label"`
				CiURL      *string `json:"ci_url"`
			} `json:"current_deploy"`
		}](t, s.call("GET", "/api/apps/3", ""))
		d := got.CurrentDeploy
		if d.Version != "v43" || d.StateLabel != tc.label || d.CiURL != nil {
			t.Errorf("%s: current deploy = %+v, want %s and no CI link", tc.mode, d, tc.label)
		}
	}
}

// A build's deploy has no actor, like one Git made, but Meridian made it:
// the app's page says so, as Activity does.
func TestBuildDeployRequestedByMeridian(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	requestedBy := func() string {
		t.Helper()
		return decode[struct {
			CurrentDeploy struct {
				RequestedBy string `json:"requested_by"`
			} `json:"current_deploy"`
		}](t, s.call("GET", "/api/apps/3", "")).CurrentDeploy.RequestedBy
	}
	s.exec(t, `INSERT INTO deploys (app_id, kind, version, commit_sha, status, created_at, updated_at)
		VALUES (3, 'deploy', 'v43', 'dddddddddddddddddddddddddddddddddddddddd', 'pending', '2026-12-01 14:30:00', '2026-12-01 14:30:00')`)
	if got := requestedBy(); got != "Git" {
		t.Errorf("a commit Git made: requested by %q, want Git", got)
	}

	s.exec(t, `UPDATE apps SET deploy_on_push = 1 WHERE id = 3`)
	*s.now = clock.Add(time.Hour) // after the deploy above
	if _, err := s.deps.Actions.DeployBuilt(context.Background(), 3, "abc1234"); err != nil {
		t.Fatal(err)
	}
	if got := requestedBy(); got != "Meridian" {
		t.Errorf("a build's deploy: requested by %q, want Meridian", got)
	}
}

func TestAppDetailBuildProblem(t *testing.T) {
	s, _ := actionsServer(t, nil)
	const problem = "Meridian can't read acme/web through the project's GitHub App installation, so it can't build it."
	s.exec(t, `UPDATE apps SET build_problem = ? WHERE id = 3`, problem)
	got := appUnits(t, s)
	if want := []string{"Set MERIDIAN_SECRETS_KEY before deploying with nodes.", problem}; !reflect.DeepEqual(got.Problems, want) {
		t.Errorf("problems = %q, want %q", got.Problems, want)
	}
}

func (s *projectsServer) switches(t *testing.T, appID int64) (bool, bool) {
	t.Helper()
	var build, deploy bool
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT build_on_push, deploy_on_push FROM apps WHERE id = ?`, appID).Scan(&build, &deploy); err != nil {
		t.Fatal(err)
	}
	return build, deploy
}

// Apps 3 and 4 are web · production and web · staging, of one config.
func TestBuildSettingsSharedAcrossDestinations(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE apps SET source_repo = 'example/web' WHERE id IN (3, 4)`)
	if w := s.call("PUT", "/api/apps/3/build-settings", `{"build_on_push":true}`); w.Code != 204 {
		t.Fatalf("build on push: %d %s", w.Code, w.Body)
	}
	for _, id := range []int64{3, 4} {
		if b, d := s.switches(t, id); !b || d {
			t.Errorf("app %d: build %v, deploy %v; want build only", id, b, d)
		}
	}
	if b, _ := s.switches(t, 1); b {
		t.Error("another config's app builds on push")
	}
	e := s.newestEvent(t)
	if e.action != "app.build_settings" || e.subjectID.Int64 != 3 || e.actorID.Int64 == 0 {
		t.Errorf("event = %+v", e)
	}

	if w := s.call("PUT", "/api/apps/3/build-settings", `{"deploy_on_push":true}`); w.Code != 204 {
		t.Fatalf("deploy on push: %d %s", w.Code, w.Body)
	}
	if b, d := s.switches(t, 3); !b || !d {
		t.Errorf("production: build %v, deploy %v; want both", b, d)
	}
	if b, d := s.switches(t, 4); !b || d {
		t.Errorf("staging: build %v, deploy %v; want build only", b, d)
	}

	if w := s.call("PUT", "/api/apps/4/build-settings", `{"build_on_push":false}`); w.Code != 204 {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if b, d := s.switches(t, 3); b || !d {
		t.Errorf("production after staging turned builds off: build %v, deploy %v", b, d)
	}
	if w := s.call("PUT", "/api/apps/99/build-settings", `{"build_on_push":true}`); w.Code != 404 {
		t.Errorf("no such app: %d %s", w.Code, w.Body)
	}
}

func TestBuildSettingsRefusedInCI(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE apps SET source_repo = 'example/web' WHERE id IN (3, 4)`)
	s.exec(t, `UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
	w := s.call("PUT", "/api/apps/3/build-settings", `{"build_on_push":true,"deploy_on_push":true}`)
	if w.Code != 422 || decode[Error](t, w).Error != "Builds work only in a project deploying with Meridian's servers." {
		t.Fatalf("ci: %d %s", w.Code, w.Body)
	}
	if b, d := s.switches(t, 3); b || d {
		t.Errorf("build %v, deploy %v; want both off", b, d)
	}
}

func TestBuildSettingsNeedASourceRepo(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	w := s.call("PUT", "/api/apps/3/build-settings", `{"build_on_push":true}`)
	if w.Code != 422 || !strings.Contains(decode[Error](t, w).Error, "meridian.source") {
		t.Fatalf("no source repo: %d %s", w.Code, w.Body)
	}
}

type buildJSON struct {
	ID         int64   `json:"id"`
	CommitSha  string  `json:"commit_sha"`
	URL        string  `json:"url"`
	Tag        string  `json:"tag"`
	Status     string  `json:"status"`
	Error      *string `json:"error"`
	CreatedAt  string  `json:"created_at"`
	StartedAt  *string `json:"started_at"`
	FinishedAt *string `json:"finished_at"`
}

func TestAppDetailBuilds(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE apps SET build_on_push = 1, deploy_on_push = 1 WHERE id = 3`)
	s.exec(t, `INSERT INTO projects (id, name, repo_full_name, created_at, updated_at) VALUES (2, 'Other', 'example/other', '2026-12-01 00:00:00', '2026-12-01 00:00:00')`)
	for i := range 22 {
		s.exec(t, `INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, created_at) VALUES (1, 'example/web', ?, 'example/web', ?, 'pushed', ?)`,
			fmt.Sprintf("%07d%s", i, strings.Repeat("0", 33)), fmt.Sprintf("%07d", i), fmt.Sprintf("2026-12-01 10:%02d:00", i))
	}
	s.exec(t, `INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, error, log, created_at, started_at, finished_at)
		VALUES (1, 'example/web', 'ffffffffffffffffffffffffffffffffffffffff', 'example/web', 'fffffff', 'failed', 'docker: no Dockerfile', 'step 1', '2026-12-01 11:00:00', '2026-12-01 11:00:01', '2026-12-01 11:00:09')`)
	// The same image in another project, and another image: not this app's.
	s.exec(t, `INSERT INTO builds (project_id, source_repo, commit_sha, image, tag, status, created_at) VALUES
		(2, 'example/web', 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'example/web2', 'eeeeeee', 'queued', '2026-12-01 12:00:00'),
		(2, 'example/web', 'dddddddddddddddddddddddddddddddddddddddd', 'example/web', 'ddddddd', 'queued', '2026-12-01 12:00:00')`)

	w := s.call("GET", "/api/apps/3", "")
	if w.Code != 200 {
		t.Fatalf("get app: %d %s", w.Code, w.Body)
	}
	got := decode[struct {
		BuildOnPush  *bool       `json:"build_on_push"`
		DeployOnPush *bool       `json:"deploy_on_push"`
		Builds       []buildJSON `json:"builds"`
	}](t, w)
	if got.BuildOnPush == nil || !*got.BuildOnPush || got.DeployOnPush == nil || !*got.DeployOnPush {
		t.Errorf("switches = %v, %v; want both on", got.BuildOnPush, got.DeployOnPush)
	}
	if len(got.Builds) != 20 {
		t.Fatalf("%d builds, want the newest 20", len(got.Builds))
	}
	first := got.Builds[0]
	str := func(v string) *string { return &v }
	want := buildJSON{ID: first.ID, CommitSha: strings.Repeat("f", 40), URL: "https://github.com/example/web/commit/" + strings.Repeat("f", 40), Tag: "fffffff", Status: "failed", Error: str("docker: no Dockerfile"),
		CreatedAt: "2026-12-01T11:00:00Z", StartedAt: str("2026-12-01T11:00:01Z"), FinishedAt: str("2026-12-01T11:00:09Z")}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("newest build:\n got %s\nwant %s", jsonOf(t, first), jsonOf(t, want))
	}
	if got.Builds[1].Tag != "0000021" || got.Builds[19].Tag != "0000003" {
		t.Errorf("order: second %s, last %s", got.Builds[1].Tag, got.Builds[19].Tag)
	}
	if strings.Contains(w.Body.String(), "step 1") {
		t.Error("the app's detail carries a build log")
	}

	// An app with no image has no builds.
	s.exec(t, `UPDATE apps SET image = NULL WHERE id = 3`)
	if got := decode[struct {
		Builds []buildJSON `json:"builds"`
	}](t, s.call("GET", "/api/apps/3", "")); got.Builds == nil || len(got.Builds) != 0 {
		t.Errorf("builds = %+v, want none", got.Builds)
	}
}

func TestBuildLogAndCancel(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	s.deps.Builds = &builds.Runner{Store: s.deps.Store, Now: s.deps.Now}
	s.handler = NewHandler(s.deps)
	s.exec(t, `INSERT INTO builds (id, project_id, source_repo, commit_sha, image, tag, status, log, created_at) VALUES
		(1, 1, 'example/web', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'example/web', 'aaaaaaa', 'queued', '', '2026-12-01 10:00:00'),
		(2, 1, 'example/web', 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 'example/web', 'bbbbbbb', 'failed', ?, '2026-12-01 10:00:00')`, "Step 1/2\nno Dockerfile\n")

	w := s.call("GET", "/api/builds/2/log", "")
	if w.Code != 200 || w.Body.String() != "Step 1/2\nno Dockerfile\n" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("log: %d %q %s", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
	if w := s.call("GET", "/api/builds/9/log", ""); w.Code != 404 {
		t.Errorf("no such build's log: %d", w.Code)
	}

	if w := s.call("POST", "/api/builds/1/cancel", ""); w.Code != 204 {
		t.Fatalf("cancel queued: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM builds WHERE id = 1 AND status = 'cancelled' AND finished_at IS NOT NULL`); n != 1 {
		t.Error("the queued build isn't cancelled")
	}
	if w := s.call("POST", "/api/builds/2/cancel", ""); w.Code != 409 || decode[Error](t, w).Error != "The build has finished." {
		t.Errorf("cancel finished: %d %s", w.Code, w.Body)
	}
	if w := s.call("POST", "/api/builds/9/cancel", ""); w.Code != 404 {
		t.Errorf("cancel missing: %d %s", w.Code, w.Body)
	}
}

func TestRebuildBuild(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	sha := func(c string) string { return strings.Repeat(c, 40) }
	s.exec(t, `INSERT INTO projects (id, name, repo_full_name, created_at, updated_at) VALUES (2, 'Other', 'example/other', '2026-12-01 00:00:00', '2026-12-01 00:00:00')`)
	s.exec(t, `INSERT INTO builds (id, project_id, source_repo, commit_sha, image, tag, status, error, log, created_at, started_at, finished_at) VALUES
		(1, 1, 'example/web', ?, 'example/web', 'aaaaaaa', 'queued', NULL, '', '2026-12-01 10:00:00', NULL, NULL),
		(2, 1, 'example/web', ?, 'example/web', 'bbbbbbb', 'failed', 'no Dockerfile', 'Step 1/2', '2026-12-01 10:01:00', '2026-12-01 10:01:01', '2026-12-01 10:01:09'),
		(3, 1, 'example/web', ?, 'example/web', 'ccccccc', 'pushed', NULL, 'done', '2026-12-01 10:02:00', '2026-12-01 10:02:01', '2026-12-01 10:02:09'),
		(4, 1, 'example/web', ?, 'example/web', 'ddddddd', 'cancelled', 'superseded by eeeeeee', '', '2026-12-01 10:03:00', NULL, '2026-12-01 10:04:00'),
		(5, 2, 'example/web', ?, 'example/web', 'eeeeeee', 'queued', NULL, '', '2026-12-01 10:04:00', NULL, NULL)`,
		sha("a"), sha("b"), sha("c"), sha("d"), sha("e"))

	if w := s.call("POST", "/api/builds/9/rebuild", ""); w.Code != 404 {
		t.Errorf("missing: %d %s", w.Code, w.Body)
	}
	for _, id := range []string{"1", "3"} {
		if w := s.call("POST", "/api/builds/"+id+"/rebuild", ""); w.Code != 409 {
			t.Errorf("build %s: %d %s, want 409", id, w.Code, w.Body)
		}
	}
	// A newer build of the image in the project is pushed: 2 would undo it.
	w := s.call("POST", "/api/builds/2/rebuild", "")
	if w.Code != 409 || !strings.Contains(decode[Error](t, w).Error, "ccccccc, is pushed") {
		t.Errorf("older than a pushed build: %d %s", w.Code, w.Body)
	}

	// 4 is the newest of project 1 (project 2's queued build is its own).
	if w := s.call("POST", "/api/builds/4/rebuild", ""); w.Code != 204 {
		t.Fatalf("rebuild: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM builds WHERE id = 4 AND status = 'queued' AND error IS NULL AND log = ''
		AND started_at IS NULL AND finished_at IS NULL`); n != 1 {
		t.Error("build 4 isn't queued afresh")
	}
	if n := s.count(t, `SELECT count(*) FROM builds WHERE id = 1 AND status = 'cancelled' AND error = 'superseded by ddddddd'`); n != 1 {
		t.Error("the older queued build isn't superseded")
	}
	if n := s.count(t, `SELECT count(*) FROM builds WHERE id = 5 AND status = 'queued'`); n != 1 {
		t.Error("another project's build was touched")
	}
	e := s.newestEvent(t)
	if e.action != "build.rebuild" || e.subjectType.String != "Project" || e.subjectID.Int64 != 1 || e.actorID.Int64 == 0 ||
		e.summary != "Queued example/web:ddddddd to build again" {
		t.Errorf("event = %+v", e)
	}
	// Queued now: a second rebuild is refused.
	if w := s.call("POST", "/api/builds/4/rebuild", ""); w.Code != 409 {
		t.Errorf("rebuild queued: %d %s", w.Code, w.Body)
	}
}

func TestDeployPausedByRollback(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	paused := func() bool {
		t.Helper()
		w := s.call("GET", "/api/apps/3", "")
		got := decode[struct {
			Paused *bool `json:"deploy_paused_by_rollback"`
		}](t, w)
		if got.Paused == nil {
			t.Fatalf("no deploy_paused_by_rollback: %s", w.Body)
		}
		return *got.Paused
	}
	if paused() {
		t.Error("paused with no roll back")
	}
	s.exec(t, `UPDATE apps SET deploy_on_push = 0, deploy_paused_at = '2026-12-01 10:00:00' WHERE id = 3`)
	if !paused() {
		t.Error("a roll back's pause isn't shown")
	}
	// Turned back on by hand: no longer paused.
	if w := s.call("PUT", "/api/apps/3/build-settings", `{"deploy_on_push":true}`); w.Code != 204 {
		t.Fatalf("on: %d %s", w.Code, w.Body)
	}
	if paused() || s.count(t, `SELECT count(*) FROM apps WHERE id = 3 AND deploy_paused_at IS NULL AND deploy_on_push = 1`) != 1 {
		t.Error("turning Deploy on push on kept the pause")
	}
	// Turned off by hand: off, not paused by a roll back.
	if w := s.call("PUT", "/api/apps/3/build-settings", `{"deploy_on_push":false}`); w.Code != 204 {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if paused() || s.count(t, `SELECT count(*) FROM apps WHERE id = 3 AND deploy_paused_at IS NULL AND deploy_on_push = 0`) != 1 {
		t.Error("turning Deploy on push off by hand reads as a roll back's pause")
	}
}
