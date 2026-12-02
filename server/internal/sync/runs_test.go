package sync

import (
	"database/sql"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost/githubtest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const workflowPath = ".github/workflows/meridian-deploy.yml"

// run is a run of the deploy workflow on main at 40 "c"s, a push, updated at
// the time given. Its start is a minute before.
func run(id int64, status, conclusion string, updated time.Time, mods ...func(*githubtest.Run)) githubtest.Run {
	started := updated.Add(-time.Minute)
	r := githubtest.Run{
		ID: id, Path: workflowPath, HeadSHA: sha("c"), HeadBranch: "main", Event: "push",
		Status: status, DisplayTitle: "Deploy", HTMLURL: "https://github.example.com/example/infra/actions/runs/" + itoa(id),
		RunAttempt: 1, RunStartedAt: &started, UpdatedAt: updated,
	}
	if conclusion != "" {
		r.Conclusion = &conclusion
	}
	for _, mod := range mods {
		mod(&r)
	}
	return r
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func at(head string) func(*githubtest.Run) { return func(r *githubtest.Run) { r.HeadSHA = head } }

// serve is the fixture at head with the version file's commit at 40 "c"s
// holding v42, and these runs, newest first.
func (w *world) serve(head string, changes map[string]*string, runs ...githubtest.Run) {
	w.fake.SetRepo(repoName, githubtest.Repo{
		Head: head, Files: w.files(changes), Runs: runs,
		History: map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}}},
	})
}

// restart is the server starting again: nothing is remembered in memory.
func (w *world) restart() {
	was := w.syncer
	w.syncer = &Syncer{Store: was.Store, Git: was.Git, Parser: was.Parser, Now: was.Now, Log: was.Log}
}

func (w *world) syncNow() {
	w.t.Helper()
	if err := w.syncer.SyncNow(w.ctx, w.projectID, false); err != nil {
		w.t.Fatalf("SyncNow: %v", err)
	}
}

func (w *world) poll() {
	w.t.Helper()
	if err := w.syncer.PollWorkflowRuns(w.ctx, w.projectID); err != nil {
		w.t.Fatalf("PollWorkflowRuns: %v", err)
	}
}

type deployRow struct {
	App, Kind, Version, Commit, Status string
	Conclusion, CIURL                  sql.NullString
	RunID, ActorID                     sql.NullInt64
	CIUpdated, Started, Finished       store.NullTime
}

func (w *world) deploys() []deployRow {
	w.t.Helper()
	rows, err := w.store.ReadDB().QueryContext(w.ctx, `
		SELECT apps.service, apps.destination, deploys.kind, deploys.version, deploys.commit_sha, deploys.status, deploys.conclusion,
		       deploys.ci_url, deploys.ci_run_id, deploys.actor_id, deploys.ci_updated_at, deploys.started_at, deploys.finished_at
		FROM deploys JOIN apps ON apps.id = deploys.app_id ORDER BY deploys.id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []deployRow
	for rows.Next() {
		var d deployRow
		var service, destination string
		if err := rows.Scan(&service, &destination, &d.Kind, &d.Version, &d.Commit, &d.Status, &d.Conclusion, &d.CIURL, &d.RunID, &d.ActorID, &d.CIUpdated, &d.Started, &d.Finished); err != nil {
			w.t.Fatal(err)
		}
		d.App = words.AppName(service, destination)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// onlyDeploy is the one deploy there is.
func (w *world) onlyDeploy() deployRow {
	w.t.Helper()
	deploys := w.deploys()
	if len(deploys) != 1 {
		w.t.Fatalf("%d deploys, want 1: %+v", len(deploys), deploys)
	}
	return deploys[0]
}

type eventRow struct {
	Action  string
	ActorID sql.NullInt64
	Details store.Details
}

func (w *world) events() []eventRow {
	w.t.Helper()
	rows, err := w.store.ReadDB().QueryContext(w.ctx, `SELECT action, actor_id, details FROM events ORDER BY id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []eventRow
	for rows.Next() {
		var e eventRow
		if err := rows.Scan(&e.Action, &e.ActorID, &e.Details); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func wantRun(t *testing.T, d deployRow, id int64, status, conclusion string) {
	t.Helper()
	if d.RunID.Int64 != id || d.Status != status || d.Conclusion.String != conclusion || d.Conclusion.Valid != (conclusion != "") {
		t.Errorf("deploy at run %+v, status %q, conclusion %+v; want run %d, %q, %q", d.RunID, d.Status, d.Conclusion, id, status, conclusion)
	}
}

func TestAWorkflowRunBecomesADeployAndMovesAlong(t *testing.T) {
	w := newWorld(t)
	w.serve(headA, nil, run(77, "in_progress", "", w.clock.Now()))
	w.syncNow()

	d := w.onlyDeploy()
	if d.App != "web · production" || d.Version != "v42" || d.Kind != "deploy" || d.Commit != sha("c") || d.ActorID.Valid {
		t.Errorf("deploy = %+v, want web · production at v42, a deploy with no actor", d)
	}
	wantRun(t, d, 77, "in_progress", "")
	if !d.Started.Valid || d.Finished.Valid {
		t.Errorf("started %+v, finished %+v: want it started and not finished", d.Started, d.Finished)
	}

	w.clock.Advance(time.Minute)
	w.serve(headA, nil, run(77, "completed", "success", w.clock.Now()))
	w.syncNow()
	d = w.onlyDeploy()
	wantRun(t, d, 77, "completed", "success")
	if !d.Finished.Valid || !d.Finished.Time.Time.Equal(w.clock.Now()) {
		t.Errorf("finished_at = %+v, want the run's update", d.Finished)
	}
}

func TestRunsOnOtherBranchesOrOfOtherWorkflowsAreIgnored(t *testing.T) {
	w := newWorld(t)
	now := w.clock.Now()
	w.serve(headA, nil,
		run(1, "completed", "success", now, func(r *githubtest.Run) { r.HeadBranch = "feature" }),
		run(2, "completed", "success", now, func(r *githubtest.Run) { r.Path = ".github/workflows/test.yml" }))
	w.syncNow()
	if deploys := w.deploys(); len(deploys) != 0 {
		t.Errorf("deploys = %+v, want none", deploys)
	}
}

func TestARunAtAHeadNotSyncedYetSyncsFirst(t *testing.T) {
	w := newWorld(t)
	w.sync(false)

	api := strings.Replace(w.fixture["deploy/api.yml"], "secret: [DATABASE_URL, API_TOKEN_PRODUCTION]", "secret: [DATABASE_URL, API_TOKEN_PRODUCTION, NEW_SECRET]", 1)
	w.serve(sha("b"), map[string]*string{"deploy/api.yml": &api}, run(5, "in_progress", "", w.clock.Now(), at(sha("b"))))
	w.poll()

	if got := w.project().LastSyncedSha.String; got != sha("b") {
		t.Errorf("last_synced_sha = %q, want the run's head", got)
	}
	var apps store.Strings
	if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT apps FROM secret_names WHERE name = 'NEW_SECRET'`).Scan(&apps); err != nil {
		t.Fatalf("NEW_SECRET: %v", err)
	}
	if !slices.Equal(apps, store.Strings{"api"}) {
		t.Errorf("NEW_SECRET apps = %q, want [api]", apps)
	}
}

func TestALateOrReplayedRunNeverMovesADeployBack(t *testing.T) {
	w := newWorld(t)
	now := w.clock.Now()
	w.serve(headA, nil, run(9, "completed", "success", now.Add(-time.Minute)))
	w.syncNow()
	wantRun(t, w.onlyDeploy(), 9, "completed", "success")

	// The same run, as GitHub said it three minutes ago, read after a restart.
	w.restart()
	w.serve(headA, nil, run(9, "in_progress", "", now.Add(-3*time.Minute)))
	w.syncNow()
	wantRun(t, w.onlyDeploy(), 9, "completed", "success")

	// The same instant, but an earlier status.
	w.restart()
	w.serve(headA, nil, run(9, "queued", "", now.Add(-time.Minute)))
	w.syncNow()
	wantRun(t, w.onlyDeploy(), 9, "completed", "success")

	// A re-run starts over.
	w.serve(headA, nil, run(9, "queued", "", now))
	w.syncNow()
	wantRun(t, w.onlyDeploy(), 9, "queued", "")
}

func TestAnOlderRunNeverTakesOver(t *testing.T) {
	w := newWorld(t)
	now := w.clock.Now()
	w.serve(headA, nil, run(12, "completed", "success", now.Add(-time.Minute)))
	w.syncNow()
	w.serve(headA, nil, run(11, "completed", "failure", now), run(12, "completed", "success", now.Add(-time.Minute)))
	w.syncNow()
	wantRun(t, w.onlyDeploy(), 12, "completed", "success")
}

func TestAFinishedRunIsRecordedOnce(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	ada := userNamed(w, "Ada")
	web := w.app("web", "production")
	w.exec(`INSERT INTO deploys (app_id, actor_id, version, commit_sha, created_at, updated_at) VALUES (?, ?, 'v42', ?, '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, web.ID, ada, sha("c"))

	now := w.clock.Now()
	for range 2 {
		w.serve(headA, nil, run(30, "in_progress", "", now))
		w.poll()
	}
	if events := w.events(); len(events) != 0 {
		t.Fatalf("events = %+v, want none while it runs", events)
	}

	w.serve(headA, nil, run(30, "completed", "failure", now.Add(time.Minute)))
	w.clock.Advance(time.Minute)
	w.poll()
	w.poll()
	events := w.events()
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one", events)
	}
	e := events[0]
	if e.Action != "app.deploy.failure" || e.ActorID.Int64 != ada {
		t.Errorf("event = %+v, want app.deploy.failure by Ada", e)
	}
	want := store.Details{
		"summary": "Deploy of web · production at v42 failed", "by": "Ada", "version": "v42", "commit": sha("c"),
		"ci_url": "https://github.example.com/example/infra/actions/runs/30",
	}
	if len(e.Details) != len(want) {
		t.Errorf("details = %+v, want %+v", e.Details, want)
	}
	for k, v := range want {
		if e.Details[k] != v {
			t.Errorf("details[%s] = %v, want %v", k, e.Details[k], v)
		}
	}
	var subject string
	var id int64
	if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT subject_type, subject_id FROM events`).Scan(&subject, &id); err != nil || subject != "App" || id != web.ID {
		t.Errorf("subject = %q %d, %v; want App %d", subject, id, err, web.ID)
	}

	w.serve(headA, nil, run(30, "completed", "success", now.Add(2*time.Minute)))
	w.clock.Advance(time.Minute)
	w.poll()
	w.poll()
	events = w.events()
	if len(events) != 2 || events[1].Action != "app.deploy.success" || events[1].Details["summary"] != "Deploy of web · production at v42 succeeded" {
		t.Errorf("events = %+v, want a second, ending succeeded", events)
	}
}

func userNamed(w *world, name string) int64 {
	w.t.Helper()
	w.exec(`INSERT INTO users (name, email_address, password_digest, created_at, updated_at) VALUES (?, ?, 'x', '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, name, strings.ToLower(name)+"@example.com")
	var id int64
	if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT id FROM users WHERE name = ?`, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestADispatchedRunIsARedeploy(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	now := w.clock.Now()
	dispatch := func(id int64, title string) githubtest.Run {
		return run(id, "completed", "success", now, at(sha("e")), func(r *githubtest.Run) { r.Event = "workflow_dispatch"; r.DisplayTitle = title })
	}
	w.serve(headA, nil, dispatch(3, "deploy deploy/nothing.yml production"), dispatch(2, "rollback deploy/web.yml production"), dispatch(1, "Deploy"))
	w.poll()
	if deploys := w.deploys(); len(deploys) != 0 {
		t.Fatalf("deploys = %+v, want none for titles naming no app", deploys)
	}

	w.serve(headA, nil, dispatch(4, "deploy deploy/web.yml production"))
	w.poll()
	d := w.onlyDeploy()
	if d.App != "web · production" || d.Kind != "redeploy" || d.Version != "v42" || d.Commit != sha("e") {
		t.Errorf("deploy = %+v, want a redeploy of web · production at v42, commit e", d)
	}
	wantRun(t, d, 4, "completed", "success")
	events := w.events()
	if len(events) != 1 || events[0].Action != "app.redeploy.success" || events[0].Details["by"] != "Git" {
		t.Fatalf("events = %+v, want app.redeploy.success by Git", events)
	}
	if summary, _ := events[0].Details["summary"].(string); !regexp.MustCompile(`^Redeploy of web · production at \S+ succeeded$`).MatchString(summary) {
		t.Errorf("summary = %q", summary)
	}
}

func TestADispatchedRunStartsOverWhenItIsAnotherRun(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	now := w.clock.Now()
	title := func(r *githubtest.Run) {
		r.Event = "workflow_dispatch"
		r.DisplayTitle = "deploy deploy/web.yml  production "
	}
	w.serve(headA, nil, run(1, "in_progress", "", now.Add(-time.Hour), at(sha("e")), title))
	w.poll()
	first := w.onlyDeploy().Started
	if !first.Valid {
		t.Fatal("started_at not set")
	}
	w.serve(headA, nil, run(2, "in_progress", "", now, at(sha("e")), title, func(r *githubtest.Run) {
		started := now.Add(-time.Second)
		r.RunStartedAt = &started
	}))
	w.poll()
	d := w.onlyDeploy()
	if !d.Started.Valid || !d.Started.Time.Time.Equal(now.Add(-time.Second)) {
		t.Errorf("started_at = %+v, want the new run's", d.Started)
	}
}

func TestOutcomeSummaries(t *testing.T) {
	for _, c := range []struct{ kind, conclusion, summary, action string }{
		{"deploy", "success", "Deploy of web at v1 succeeded", "app.deploy.success"},
		{"rollback", "failure", "Rollback of web to v1 failed", "app.rollback.failure"},
		{"redeploy", "cancelled", "Redeploy of web at v1 was cancelled", "app.redeploy.cancelled"},
		{"deploy", "timed_out", "Deploy of web at v1 timed out", "app.deploy.timed_out"},
		{"deploy", "action_required", "Deploy of web at v1 ended: action required", "app.deploy.action_required"},
		{"deploy", "", "Deploy of web at v1 ended: no conclusion", "app.deploy.finished"},
	} {
		if got := outcomeSummary(c.kind, "web", "v1", c.conclusion); got != c.summary {
			t.Errorf("%s %q: summary %q, want %q", c.kind, c.conclusion, got, c.summary)
		}
		if got := outcomeAction(c.kind, c.conclusion); got != c.action {
			t.Errorf("%s %q: action %q, want %q", c.kind, c.conclusion, got, c.action)
		}
	}
}

func TestOnlyRunsChangedSinceTheLastPollAreTracked(t *testing.T) {
	w := newWorld(t)
	w.serve(headA, nil)
	w.sync(false)
	api := w.app("api", "")
	w.exec(`INSERT INTO deploys (app_id, version, commit_sha, created_at, updated_at) VALUES (?, 'v1', ?, '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, api.ID, sha("d"))

	now := w.clock.Now()
	older := run(1, "in_progress", "", now.Add(-2*time.Minute))
	newer := run(2, "in_progress", "", now.Add(-time.Minute), at(sha("d")))
	w.serve(headA, nil, newer, older)
	w.poll()
	deploys := w.deploys()
	if len(deploys) != 2 || deploys[0].Status != "in_progress" || deploys[1].Status != "in_progress" {
		t.Fatalf("deploys = %+v, want both tracked", deploys)
	}

	finished := older
	finished.Status = "completed"
	conclusion := "success"
	finished.Conclusion = &conclusion
	w.serve(headA, nil, newer, finished)
	w.poll()
	for _, d := range w.deploys() {
		if d.Status != "in_progress" {
			t.Errorf("%s is %q: a run that didn't change its update time was tracked", d.App, d.Status)
		}
	}
}

// What a poll has seen is the syncer's, per project, repository and branch.
func TestPollMarksBelongToTheProjectsRepositoryAndBranch(t *testing.T) {
	project := db.Project{ID: 1, RepoFullName: "Example/Infra", DefaultBranch: "main"}
	var s Syncer
	s.marks.set(markOf(project), time.Unix(100, 0))

	same := project
	same.RepoFullName = "example/infra"
	if seen, ok := s.marks.get(markOf(same)); !ok || !seen.Equal(time.Unix(100, 0)) {
		t.Errorf("the repository in another case has no mark: GitHub names it the same")
	}
	for what, change := range map[string]func(*db.Project){
		"another repository": func(p *db.Project) { p.RepoFullName = "example/other" },
		"another branch":     func(p *db.Project) { p.DefaultBranch = "release" },
		"another project":    func(p *db.Project) { p.ID = 2 },
	} {
		other := project
		change(&other)
		if _, ok := s.marks.get(markOf(other)); ok {
			t.Errorf("%s has the mark", what)
		}
	}
	var another Syncer
	if _, ok := another.marks.get(markOf(project)); ok {
		t.Error("another syncer has the mark")
	}
}

func (w *world) nodes() {
	w.t.Helper()
	w.exec(`UPDATE projects SET deploy_mode = 'nodes' WHERE id = ?`, w.projectID)
}

func TestRunsSkipNodesProjects(t *testing.T) {
	w := newWorld(t)
	w.nodes()
	w.serve(headA, nil, run(77, "in_progress", "", w.clock.Now()))
	w.sync(false)
	w.poll()
	if n := w.fake.Count("GET", "/repos/example/infra/actions/runs"); n != 0 {
		t.Errorf("%d workflow runs reads, want none for a nodes project", n)
	}
	if d := w.deploys(); len(d) != 0 {
		t.Errorf("deploys = %+v, want none from runs", d)
	}
}

func TestAPushToANodesAppIsADeploy(t *testing.T) {
	w := newWorld(t)
	w.nodes()
	history := []githubtest.Commit{{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}}
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	// Seeing history for the first time is no deploy.
	if d := w.deploys(); len(d) != 0 {
		t.Fatalf("deploys after the first sync = %+v, want none", d)
	}

	// Two commits land between syncs: one deploy, of the newest.
	w.clock.Advance(time.Minute)
	history = append([]githubtest.Commit{{SHA: sha("e"), Content: "v44\n"}, {SHA: sha("d"), Content: "v43\n"}}, history...)
	w.setRepo(map[string]*string{versionFile: ptr("v44\n")}, sha("e"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	d := w.onlyDeploy()
	if d.App != "web · production" || d.Kind != "deploy" || d.Version != "v44" || d.Commit != sha("e") ||
		d.Status != "pending" || d.ActorID.Valid {
		t.Errorf("deploy = %+v, want a pending deploy of v44 at %s with no actor", d, sha("e"))
	}
	var created store.Time
	if err := w.store.ReadDB().QueryRow(`SELECT created_at FROM deploys`).Scan(&created); err != nil || !created.Time.Equal(w.clock.Now()) {
		t.Errorf("created_at = %v, %v; want %v", created, err, w.clock.Now())
	}

	// A commit Meridian already recorded a deploy for gets no second one.
	w.clock.Advance(time.Minute)
	w.exec(`INSERT INTO deploys (app_id, kind, version, commit_sha, status, created_at, updated_at) VALUES (?, 'deploy', 'v45', ?, 'pending', ?, ?)`,
		w.app("web", "production").ID, sha("f"), store.Time{Time: w.clock.Now()}, store.Time{Time: w.clock.Now()})
	history = append([]githubtest.Commit{{SHA: sha("f"), Content: "v45\n"}}, history...)
	w.setRepo(map[string]*string{versionFile: ptr("v45\n")}, sha("f"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	if n := w.count(`SELECT count(*) FROM deploys`); n != 2 {
		t.Errorf("%d deploys, want 2", n)
	}
}

func TestAPushToACIAppMakesNoDeployInSync(t *testing.T) {
	w := newWorld(t)
	history := []githubtest.Commit{{SHA: sha("c"), Content: "v42\n"}}
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	history = append([]githubtest.Commit{{SHA: sha("d"), Content: "v43\n"}}, history...)
	w.setRepo(map[string]*string{versionFile: ptr("v43\n")}, sha("d"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	if d := w.deploys(); len(d) != 0 {
		t.Errorf("deploys = %+v, want none: CI's runs make them", d)
	}
}

func TestAPushToANodesAppWithNoServerIsNoDeploy(t *testing.T) {
	// Every host in a config that parses becomes a server, so an app with
	// no assignment can't come from Git today: recordPush guards it anyway,
	// as a redeploy of such an app is refused.
	w := newWorld(t)
	w.nodes()
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}}})
	w.sync(false)
	app := w.app("web", "production")
	push := release{version: "v43", commitSHA: sha("d")}

	w.exec(`DELETE FROM assignments WHERE app_id = ?`, app.ID)
	w.writeTx(func(q *db.Queries) error { return recordPush(w.ctx, q, app.ID, push, w.clock.Now()) })
	if d := w.deploys(); len(d) != 0 {
		t.Errorf("deploys = %+v, want none for an app on no server", d)
	}

	w.sync(true) // its assignments come back from Git
	w.writeTx(func(q *db.Queries) error { return recordPush(w.ctx, q, app.ID, push, w.clock.Now()) })
	if d := w.onlyDeploy(); d.Version != "v43" || d.Commit != sha("d") {
		t.Errorf("deploy = %+v, want v43 once the app has servers", d)
	}
}

func TestAPushToANodesAppWithNoVersionFileIsNoDeploy(t *testing.T) {
	// api has no version file: its releases are commits to its config, and
	// its unit has no version a node could report, so a deploy of one
	// would wait forever.
	w := newWorld(t)
	w.nodes()
	const apiConfig = "deploy/api.yml"
	history := []githubtest.Commit{{SHA: sha("c")}}
	w.setRepo(nil, headA, map[string][]githubtest.Commit{apiConfig: history})
	w.sync(false)

	w.clock.Advance(time.Minute)
	history = append([]githubtest.Commit{{SHA: sha("d")}}, history...)
	w.setRepo(map[string]*string{apiConfig: ptr(w.fixture[apiConfig] + "\n# changed\n")}, sha("d"), map[string][]githubtest.Commit{apiConfig: history})
	w.sync(false)
	if n := w.count(`SELECT count(*) FROM releases JOIN apps ON apps.id = releases.app_id WHERE apps.service = 'api'`); n != 2 {
		t.Fatalf("%d api releases, want 2", n)
	}
	if d := w.deploys(); len(d) != 0 {
		t.Errorf("deploys = %+v, want none for an app with no version file", d)
	}
}
