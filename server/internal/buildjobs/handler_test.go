package buildjobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type fakeGit struct{ githost.Host }

func (fakeGit) Tarball(_ context.Context, r githost.Repo, sha string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("tar of " + r.FullName + "@" + sha)), nil
}

type env struct {
	t     *testing.T
	st    *store.Store
	h     *Handler
	lines []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, st: storetest.NewMigrated(t)}
	e.h = &Handler{Store: e.st, Git: fakeGit{}, Now: func() time.Time { return now },
		Lines: func(_ int64, text string) { e.lines = append(e.lines, text) }}
	return e
}

// server joins a server with roles and returns its agent token.
func (e *env) server(name string, roles ...string) string {
	e.t.Helper()
	tok, err := join.CreateToken(context.Background(), e.st, roles, now)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := join.Join(context.Background(), e.st, nodeapi.JoinRequest{Token: tok, Hostname: name, MachineID: name}, now)
	if err != nil {
		e.t.Fatal(err)
	}
	return res.AgentToken
}

// service makes a repo service and returns its id.
func (e *env) service(name string) int64 {
	e.t.Helper()
	s := service.Defaults(service.KindRepo)
	s.Source.Repo, s.Source.Branch, s.Source.RootDir, s.Source.InstallationID = "bigint/"+name, "main", "api", 7
	s.StartCommand = "./run"
	raw, _ := json.Marshal(s)
	var id int64
	e.write(func(q *db.Queries) error {
		p, err := q.GetProject(context.Background(), 1)
		if err == sql.ErrNoRows {
			p, err = q.CreateProject(context.Background(), db.CreateProjectParams{Name: "shop", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		}
		if err != nil {
			return err
		}
		svc, err := q.CreateService(context.Background(), db.CreateServiceParams{ProjectID: p.ID, Name: name, Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		id = svc.ID
		return err
	})
	return id
}

func (e *env) write(f func(q *db.Queries) error) {
	e.t.Helper()
	if err := e.st.WriteTx(context.Background(), func(tx *sql.Tx) error { return f(db.New(tx)) }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) queue(serviceID int64, sha string, at time.Time) db.Deployment {
	e.t.Helper()
	d, err := deployments.Queue(context.Background(), e.st, nil, deployments.Request{ServiceID: serviceID, Kind: deployments.KindPush, SHA: sha}, at)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) deployment(id int64) db.Deployment {
	e.t.Helper()
	d, err := db.New(e.st.ReadDB()).GetDeployment(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) do(method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) claim(token string) nodeapi.BuildJob {
	e.t.Helper()
	w := e.do("POST", "/agent/builds/claim", token, "")
	if w.Code != 200 {
		e.t.Fatalf("claim: %d %s", w.Code, w.Body)
	}
	var job nodeapi.BuildJob
	if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
		e.t.Fatal(err)
	}
	return job
}

func path(id int64, what string) string {
	return "/agent/builds/" + strconv.FormatInt(id, 10) + "/" + what
}

func TestClaimNeedsBuilderRole(t *testing.T) {
	e := newEnv(t)
	node := e.server("node1", "node")
	e.queue(e.service("web"), "aaa", now)
	if w := e.do("POST", "/agent/builds/claim", node, ""); w.Code != 403 {
		t.Fatalf("a node claimed: %d %s", w.Code, w.Body)
	}
	if w := e.do("POST", "/agent/builds/claim", "nonsense", ""); w.Code != 401 {
		t.Fatalf("a stranger claimed: %d", w.Code)
	}
}

func TestClaimOldestFirst(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web, api := e.service("web"), e.service("api")
	first := e.queue(api, "aaa", now)
	e.queue(web, "bbb", now.Add(time.Second))
	job := e.claim(builder)
	want := nodeapi.BuildJob{ID: first.ID, Repo: "bigint/api", Commit: "aaa", RootDir: "api", StartCommand: "./run",
		Image: "10.210.0.1:5000/1-" + strconv.FormatInt(api, 10) + ":d" + strconv.FormatInt(first.ID, 10)}
	if job != want {
		t.Fatalf("job = %+v\nwant  %+v", job, want)
	}
	if d := e.deployment(first.ID); d.Status != "building" || !d.ServerID.Valid {
		t.Fatalf("claimed = %+v", d)
	}
	w := e.do("GET", path(first.ID, "source"), builder, "")
	if w.Code != 200 || w.Body.String() != "tar of bigint/api@aaa" {
		t.Fatalf("source: %d %s", w.Code, w.Body)
	}
	e.claim(builder)
	if w := e.do("POST", "/agent/builds/claim", builder, ""); w.Code != 204 {
		t.Fatalf("an empty queue: %d", w.Code)
	}
}

func TestLogCapped(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	d := e.queue(e.service("web"), "aaa", now)
	e.claim(builder)
	chunk := strings.Repeat("x", 63<<10) + "\n"
	for range 20 {
		if w := e.do("POST", path(d.ID, "log"), builder, chunk); w.Code != 200 {
			t.Fatalf("log: %d %s", w.Code, w.Body)
		}
	}
	if w := e.do("POST", path(d.ID, "log"), builder, ""); w.Code != 200 {
		t.Fatalf("an empty log: %d", w.Code)
	}
	if w := e.do("POST", path(d.ID, "log"), builder, strings.Repeat("y", 65<<10)); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a big write: %d", w.Code)
	}
	if n := len(e.deployment(d.ID).BuildLog); n > MaxBuildLogBytes || n < MaxBuildLogBytes-(64<<10) {
		t.Fatalf("log is %d bytes", n)
	}
	if len(e.lines) != 20 {
		t.Fatalf("%d live writes", len(e.lines))
	}
}

func TestLogAfterCancel409(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	d := e.queue(e.service("web"), "aaa", now)
	e.claim(builder)
	if _, err := deployments.Cancel(context.Background(), e.st, d.ID, now); err != nil {
		t.Fatal(err)
	}
	if w := e.do("POST", path(d.ID, "log"), builder, "step 2\n"); w.Code != 409 {
		t.Fatalf("log after cancel: %d", w.Code)
	}
	if w := e.do("POST", path(d.ID, "finish"), builder, `{"digest":"sha256:abc"}`); w.Code != 409 {
		t.Fatalf("finish after cancel: %d", w.Code)
	}
	if got := e.deployment(d.ID).Status; got != "cancelled" {
		t.Fatalf("status = %s", got)
	}
}

func TestFinishWithErrorKeepsActive(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web := e.service("web")
	old := e.queue(web, "aaa", now)
	e.claim(builder)
	if w := e.do("POST", path(old.ID, "finish"), builder, `{"digest":"sha256:aaa"}`); w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	got := e.deployment(old.ID)
	if got.Status != "deploying" || !strings.HasSuffix(got.Image, ":d"+strconv.FormatInt(old.ID, 10)+"@sha256:aaa") {
		t.Fatalf("finished = %+v", got)
	}
	e.write(func(q *db.Queries) error {
		return q.ActivateDeployment(context.Background(), db.ActivateDeploymentParams{FinishedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, ID: old.ID})
	})

	next := e.queue(web, "bbb", now.Add(time.Minute))
	e.claim(builder)
	if w := e.do("POST", path(next.ID, "finish"), builder, `{"error":"kaji build stopped before the build finished"}`); w.Code != 200 {
		t.Fatalf("finish with error: %d %s", w.Code, w.Body)
	}
	if d := e.deployment(next.ID); d.Status != "failed" || d.Error.String != "kaji build stopped before the build finished" {
		t.Fatalf("failed = %+v", d)
	}
	if d := e.deployment(old.ID); d.Status != "active" {
		t.Fatalf("the active deployment is %s", d.Status)
	}
	// A retried finish changes nothing.
	if w := e.do("POST", path(next.ID, "finish"), builder, `{"digest":"sha256:bbb"}`); w.Code != 409 {
		t.Fatalf("a second finish: %d", w.Code)
	}
	if d := e.deployment(next.ID); d.Status != "failed" {
		t.Fatalf("a second finish flipped it to %s", d.Status)
	}
}

func TestRequeueStale(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	d := e.queue(e.service("web"), "aaa", now)
	e.claim(builder)
	if err := RequeueStale(context.Background(), e.st, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := e.deployment(d.ID).Status; got != "queued" {
		t.Fatalf("status = %s", got)
	}
}

func (e *env) activate(id int64) {
	e.t.Helper()
	e.write(func(q *db.Queries) error {
		return q.ActivateDeployment(context.Background(), db.ActivateDeploymentParams{FinishedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, ID: id})
	})
}

// built queues, claims and finishes a build of sha, and makes it active.
func (e *env) built(builder string, serviceID int64, sha string) db.Deployment {
	e.t.Helper()
	d := e.queue(serviceID, sha, now)
	e.claim(builder)
	if w := e.do("POST", path(d.ID, "finish"), builder, `{"digest":"sha256:`+sha+`"}`); w.Code != 200 {
		e.t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	e.activate(d.ID)
	return e.deployment(d.ID)
}

func (e *env) countActive(serviceID int64) int {
	e.t.Helper()
	var n int
	if err := e.st.ReadDB().QueryRow("SELECT COUNT(*) FROM deployments WHERE service_id = ? AND status = 'active'", serviceID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// A build that finishes after a newer deployment went out doesn't deploy
// over it: the newer one keeps running, alone.
func TestFinishAfterNewerActiveIsReplaced(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web := e.service("web")
	first := e.built(builder, web, "aaa")

	late := e.queue(web, "bbb", now.Add(time.Minute))
	e.claim(builder)
	newer, err := deployments.Redeploy(context.Background(), e.st, nil, web, 0, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if newer.Status != "deploying" || newer.Image != first.Image {
		t.Fatalf("redeploy = %+v", newer)
	}
	e.activate(newer.ID)
	e.write(func(q *db.Queries) error {
		return q.RemoveOtherActive(context.Background(), db.RemoveOtherActiveParams{Now: store.NullTime{Time: store.Time{Time: now}, Valid: true}, ServiceID: web, Keep: newer.ID})
	})

	if w := e.do("POST", path(late.ID, "finish"), builder, `{"digest":"sha256:bbb"}`); w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	got := e.deployment(late.ID)
	if got.Status != "removed" || !strings.Contains(got.BuildLog, "A newer deployment replaced this one.") {
		t.Fatalf("late build = %s, log %q", got.Status, got.BuildLog)
	}
	cur, err := db.New(e.st.ReadDB()).CurrentDeployment(context.Background(), web)
	if err != nil || cur.ID != newer.ID {
		t.Fatalf("current = %d %v, want %d", cur.ID, err, newer.ID)
	}
	if n := e.countActive(web); n != 1 {
		t.Fatalf("%d active deployments", n)
	}
}

// The same holds while the newer deployment is still deploying.
func TestFinishAfterNewerDeployingIsReplaced(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web := e.service("web")
	e.built(builder, web, "aaa")

	late := e.queue(web, "bbb", now.Add(time.Minute))
	e.claim(builder)
	newer, err := deployments.Redeploy(context.Background(), e.st, nil, web, 0, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if w := e.do("POST", path(late.ID, "finish"), builder, `{"digest":"sha256:bbb"}`); w.Code != 200 {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	if got := e.deployment(late.ID).Status; got != "removed" {
		t.Fatalf("late build = %s", got)
	}
	if got := e.deployment(newer.ID).Status; got != "deploying" {
		t.Fatalf("newer = %s", got)
	}
	cur, err := db.New(e.st.ReadDB()).CurrentDeployment(context.Background(), web)
	if err != nil || cur.ID != newer.ID {
		t.Fatalf("current = %d %v, want %d", cur.ID, err, newer.ID)
	}
}

// A rollback cancels the service's build in progress: its builder hears 409.
func TestRollbackCancelsBuilding(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web := e.service("web")
	first := e.built(builder, web, "aaa")

	late := e.queue(web, "bbb", now.Add(time.Minute))
	e.claim(builder)
	if _, err := deployments.Rollback(context.Background(), e.st, nil, first.ID, 0, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := e.deployment(late.ID).Status; got != "cancelled" {
		t.Fatalf("the build in progress is %s", got)
	}
	if w := e.do("POST", path(late.ID, "log"), builder, ""); w.Code != 409 {
		t.Fatalf("log after rollback: %d", w.Code)
	}
	if w := e.do("POST", path(late.ID, "finish"), builder, `{"digest":"sha256:bbb"}`); w.Code != 409 {
		t.Fatalf("finish after rollback: %d", w.Code)
	}
	if n := e.countActive(web); n != 1 {
		t.Fatalf("%d active deployments", n)
	}
}

func (e *env) at(t time.Time) { e.h.Now = func() time.Time { return t } }

// A build whose builder goes quiet for BuilderQuietAfter fails; the active
// deployment keeps serving.
func TestFailQuietBuilds(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	web := e.service("web")
	first := e.built(builder, web, "aaa")
	d := e.queue(web, "bbb", now.Add(time.Minute))
	e.at(now.Add(time.Minute))
	e.claim(builder)
	e.at(now.Add(2 * time.Minute))
	if w := e.do("POST", path(d.ID, "log"), builder, "step 1\n"); w.Code != 200 {
		t.Fatalf("log: %d", w.Code)
	}
	if n, err := FailQuietBuilds(context.Background(), e.st, now.Add(11*time.Minute)); err != nil || n != 0 {
		t.Fatalf("failed %d builds, %v", n, err)
	}
	if got := e.deployment(d.ID).Status; got != "building" {
		t.Fatalf("a build heard from 9 minutes ago is %s", got)
	}
	if n, err := FailQuietBuilds(context.Background(), e.st, now.Add(13*time.Minute)); err != nil || n != 1 {
		t.Fatalf("failed %d builds, %v", n, err)
	}
	got := e.deployment(d.ID)
	if got.Status != "failed" || got.Error.String != "The builder stopped answering." || got.BuildLog != "step 1\nThe builder stopped answering.\n" {
		t.Fatalf("quiet build = %s %q, log %q", got.Status, got.Error.String, got.BuildLog)
	}
	if got := e.deployment(first.ID).Status; got != "active" {
		t.Fatalf("the active deployment is %s", got)
	}
}

// An empty log write is the builder's heartbeat: a long quiet build lives.
func TestEmptyLogKeepsBuildAlive(t *testing.T) {
	e := newEnv(t)
	builder := e.server("builder1", "builder")
	d := e.queue(e.service("web"), "aaa", now)
	e.claim(builder)
	for m := 1; m <= 20; m++ {
		e.at(now.Add(time.Duration(m) * time.Minute))
		if w := e.do("POST", path(d.ID, "log"), builder, ""); w.Code != 200 {
			t.Fatalf("heartbeat: %d", w.Code)
		}
	}
	if n, err := FailQuietBuilds(context.Background(), e.st, now.Add(25*time.Minute)); err != nil || n != 0 {
		t.Fatalf("failed %d builds, %v", n, err)
	}
	if got := e.deployment(d.ID).Status; got != "building" {
		t.Fatalf("status = %s", got)
	}
}
