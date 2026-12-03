package deployments_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type env struct {
	t  *testing.T
	st *store.Store
	v  *vault.Vault
	id int64 // the service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	v, err := vault.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: storetest.NewMigrated(t), v: v}
	s := service.Defaults(service.KindRepo)
	s.Source.Repo, s.Source.Branch = "bigint/shop", "main"
	raw, _ := json.Marshal(s)
	e.write(func(q *db.Queries) error {
		p, err := q.CreateProject(context.Background(), db.CreateProjectParams{Name: "shop", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		svc, err := q.CreateService(context.Background(), db.CreateServiceParams{ProjectID: p.ID, Name: "web", Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		e.id = svc.ID
		return err
	})
	return e
}

func (e *env) write(f func(q *db.Queries) error) {
	e.t.Helper()
	if err := e.st.WriteTx(context.Background(), func(tx *sql.Tx) error { return f(db.New(tx)) }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) q() *db.Queries { return db.New(e.st.ReadDB()) }

func (e *env) deployment(id int64) db.Deployment {
	e.t.Helper()
	d, err := e.q().GetDeployment(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) service() db.GetServiceRow {
	e.t.Helper()
	s, err := e.q().GetService(context.Background(), e.id)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// active makes the service's built deployment of sha, now running.
func (e *env) active(sha, image string, at time.Time) db.Deployment {
	e.t.Helper()
	d, err := deployments.Queue(context.Background(), e.st, e.v, deployments.Request{ServiceID: e.id, Kind: deployments.KindPush, SHA: sha}, at)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE deployments SET status = 'active', image = ? WHERE id = ?`, image, d.ID)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return e.deployment(d.ID)
}

func (e *env) setVariables(vars map[string]string, at time.Time) {
	e.t.Helper()
	e.write(func(q *db.Queries) error {
		if err := deployments.SetVariables(context.Background(), q, e.v, e.id, vars, at); err != nil {
			return err
		}
		return q.TouchServiceVariables(context.Background(), db.TouchServiceVariablesParams{VariablesChangedAt: store.NullTime{Time: store.Time{Time: at}, Valid: true}, UpdatedAt: store.Time{Time: at}, ID: e.id})
	})
}

func (e *env) draft(change func(*service.Settings)) {
	e.t.Helper()
	var s service.Settings
	if err := json.Unmarshal(e.service().Settings, &s); err != nil {
		e.t.Fatal(err)
	}
	change(&s)
	raw, _ := json.Marshal(s)
	e.write(func(q *db.Queries) error {
		return q.SetServiceDraft(context.Background(), db.SetServiceDraftParams{Draft: raw, UpdatedAt: store.Time{Time: now}, ID: e.id})
	})
}

func TestQueueReplacesQueued(t *testing.T) {
	e := newEnv(t)
	first, err := deployments.Queue(context.Background(), e.st, e.v, deployments.Request{ServiceID: e.id, Kind: deployments.KindPush, SHA: "aaa"}, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := deployments.Queue(context.Background(), e.st, e.v, deployments.Request{ServiceID: e.id, Kind: deployments.KindPush, SHA: "bbb"}, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got := e.deployment(first.ID).Status; got != "cancelled" {
		t.Fatalf("first = %s", got)
	}
	if second.Status != "queued" || e.service().LastHead.String != "bbb" {
		t.Fatalf("second = %+v, head %q", second, e.service().LastHead.String)
	}
}

func TestApplyHealthPathOnlyRedeploys(t *testing.T) {
	e := newEnv(t)
	old := e.active("aaa", "10.210.0.2:5000/1-1:d1@sha256:abc", now)
	e.draft(func(s *service.Settings) { s.HealthPath = "/up" })
	d, err := deployments.Apply(context.Background(), e.st, e.v, e.id, 0, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "deploying" || d.Image != old.Image || d.Kind != "redeploy" {
		t.Fatalf("deployment = %+v", d)
	}
	var s service.Settings
	json.Unmarshal(d.Settings, &s)
	if s.HealthPath != "/up" || e.service().Draft != nil {
		t.Fatalf("settings = %+v, draft %s", s, e.service().Draft)
	}
}

func TestApplyRootDirBuilds(t *testing.T) {
	e := newEnv(t)
	e.active("aaa", "10.210.0.2:5000/1-1:d1@sha256:abc", now)
	e.draft(func(s *service.Settings) { s.Source.RootDir = "api" })
	d, err := deployments.Apply(context.Background(), e.st, e.v, e.id, 0, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "queued" || d.Image != "" || d.CommitSha != "aaa" {
		t.Fatalf("deployment = %+v", d)
	}
	if _, err := deployments.Apply(context.Background(), e.st, e.v, e.id, 0, nil, now.Add(2*time.Minute)); err != deployments.ErrNothingToApply {
		t.Fatalf("a second apply: %v", err)
	}
}

type fakeGit struct {
	githost.Host
	sha string
}

func (f *fakeGit) HeadSHA(context.Context, githost.Repo) (string, error) { return f.sha, nil }
func (f *fakeGit) Commits(context.Context, githost.Repo, string, int) ([]githost.Commit, error) {
	return []githost.Commit{{SHA: f.sha, Message: "new"}}, nil
}

func TestRollbackPausesAutoDeploy(t *testing.T) {
	e := newEnv(t)
	first := e.active("aaa", "reg/1-1:d1@sha256:a", now)
	e.active("bbb", "reg/1-1:d2@sha256:b", now.Add(time.Minute))
	d, err := deployments.Rollback(context.Background(), e.st, e.v, first.ID, 0, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "rollback" || d.Status != "deploying" || d.Image != first.Image {
		t.Fatalf("rollback = %+v", d)
	}
	if !e.service().AutoDeployPausedAt.Valid {
		t.Fatal("auto-deploy is still on")
	}
	gh := &github.Deps{Store: e.st, Vault: e.v, Git: &fakeGit{sha: "ccc"}, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	if err := gh.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.q().NewestDeployment(context.Background(), e.id); n.ID != d.ID {
		t.Fatalf("a push after the rollback deployed: %+v", n)
	}
}

func TestRollbackRestoresVariables(t *testing.T) {
	e := newEnv(t)
	e.setVariables(map[string]string{"TOKEN": "one"}, now)
	first := e.active("aaa", "reg/1-1:d1@sha256:a", now.Add(time.Second))
	e.setVariables(map[string]string{"TOKEN": "two", "EXTRA": "x"}, now.Add(time.Minute))
	e.active("bbb", "reg/1-1:d2@sha256:b", now.Add(2*time.Minute))
	if _, err := deployments.Rollback(context.Background(), e.st, e.v, first.ID, 0, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	vars, err := deployments.Variables(context.Background(), e.q(), e.v, e.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(vars) != 1 || vars["TOKEN"] != "one" {
		t.Fatalf("variables = %v", vars)
	}
}

// markActive says a deployment's node reported it running.
func (e *env) markActive(id int64) {
	e.t.Helper()
	if err := e.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE deployments SET status = 'active' WHERE id = ?`, id)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestApplyVariablesOnlyRedeploysTheActiveImage(t *testing.T) {
	e := newEnv(t)
	first := e.active("aaa", "reg/1-1:d1@sha256:a", now)
	e.active("bbb", "reg/1-1:d2@sha256:b", now.Add(time.Minute))
	rolled, err := deployments.Rollback(context.Background(), e.st, e.v, first.ID, 0, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	e.markActive(rolled.ID)
	e.setVariables(map[string]string{"TOKEN": "new"}, now.Add(3*time.Minute))
	d, err := deployments.Apply(context.Background(), e.st, e.v, e.id, 0, nil, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "redeploy" || d.Status != "deploying" || d.Image != first.Image || d.CommitSha != "aaa" {
		t.Fatalf("deployment = %+v", d)
	}
}
