package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

const secret = "webhook-secret"

// fakeGit answers the branch head for every repository.
type fakeGit struct {
	githost.Host
	sha, message string
}

func (f *fakeGit) HeadSHA(context.Context, githost.Repo) (string, error) { return f.sha, nil }
func (f *fakeGit) Commits(context.Context, githost.Repo, string, int) ([]githost.Commit, error) {
	return []githost.Commit{{SHA: f.sha, Message: f.message}}, nil
}

// repoService makes a project and a repo service on bigint/shop's main.
func repoService(t *testing.T, st *store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	s := service.Defaults(service.KindRepo)
	s.Source.Repo, s.Source.Branch = "bigint/shop", "main"
	raw, _ := json.Marshal(s)
	var id int64
	write(t, st, func(q *db.Queries) error {
		p, err := q.CreateProject(ctx, db.CreateProjectParams{Name: "shop", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		svc, err := q.CreateService(ctx, db.CreateServiceParams{ProjectID: p.ID, Name: "web", Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		id = svc.ID
		return err
	})
	return id
}

func write(t *testing.T, st *store.Store, f func(q *db.Queries) error) {
	t.Helper()
	if err := st.WriteTx(context.Background(), func(tx *sql.Tx) error { return f(db.New(tx)) }); err != nil {
		t.Fatal(err)
	}
}

func deploymentsOf(t *testing.T, st *store.Store, id int64) []db.ListDeploymentsOfServiceRow {
	t.Helper()
	ds, err := db.New(st.ReadDB()).ListDeploymentsOfService(context.Background(), db.ListDeploymentsOfServiceParams{ServiceID: id, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func lastHead(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	s, err := db.New(st.ReadDB()).GetService(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.LastHead.String
}

func newDeps(t *testing.T) (*Deps, *fakeGit) {
	st := storetest.NewMigrated(t)
	git := &fakeGit{}
	return &Deps{Store: st, Git: git, Now: func() time.Time { return now },
		Secret: func(context.Context) (string, error) { return secret, nil }}, git
}

func push(t *testing.T, d *Deps, sig, sha, message string) int {
	t.Helper()
	body := `{"ref":"refs/heads/main","after":"` + sha + `","repository":{"full_name":"bigint/shop"},"installation":{"id":7},"head_commit":{"id":"` + sha + `","message":"` + message + `"}}`
	if sig == "" {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write([]byte(body))
		sig = "sha256=" + hex.EncodeToString(m.Sum(nil))
	}
	r := httptest.NewRequest("POST", "/github/webhook", strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-Hub-Signature-256", sig)
	w := httptest.NewRecorder()
	d.ServeWebhook(w, r)
	return w.Code
}

func TestWebhookBadSignature401(t *testing.T) {
	d, _ := newDeps(t)
	id := repoService(t, d.Store)
	if code := push(t, d, "sha256=00", "abc", "ship it"); code != http.StatusUnauthorized {
		t.Fatalf("code = %d", code)
	}
	if n := len(deploymentsOf(t, d.Store, id)); n != 0 {
		t.Fatalf("%d deployments", n)
	}
}

func TestWebhookPushQueuesOnce(t *testing.T) {
	d, git := newDeps(t)
	id := repoService(t, d.Store)
	if code := push(t, d, "", "abc123", "ship it"); code != http.StatusAccepted {
		t.Fatalf("code = %d", code)
	}
	git.sha, git.message = "abc123", "ship it"
	if err := d.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	ds := deploymentsOf(t, d.Store, id)
	if len(ds) != 1 || ds[0].CommitSha != "abc123" || ds[0].Kind != "push" || ds[0].Status != "queued" {
		t.Fatalf("deployments = %+v", ds)
	}
}

func TestSkipCI(t *testing.T) {
	d, _ := newDeps(t)
	id := repoService(t, d.Store)
	push(t, d, "", "def456", "docs only [skip ci]")
	if n := len(deploymentsOf(t, d.Store, id)); n != 0 {
		t.Fatalf("%d deployments", n)
	}
	if h := lastHead(t, d.Store, id); h != "def456" {
		t.Fatalf("last head = %q", h)
	}
}

func TestPollPausedService(t *testing.T) {
	d, git := newDeps(t)
	id := repoService(t, d.Store)
	write(t, d.Store, func(q *db.Queries) error {
		return q.PauseAutoDeploy(context.Background(), db.PauseAutoDeployParams{
			AutoDeployPausedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, UpdatedAt: store.Time{Time: now}, ID: id,
		})
	})
	git.sha, git.message = "fff000", "new"
	if err := d.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(deploymentsOf(t, d.Store, id)); n != 0 {
		t.Fatalf("%d deployments", n)
	}
}

func TestPollPausedServiceRecordsTheHead(t *testing.T) {
	d, git := newDeps(t)
	id := repoService(t, d.Store)
	write(t, d.Store, func(q *db.Queries) error {
		return q.PauseAutoDeploy(context.Background(), db.PauseAutoDeployParams{
			AutoDeployPausedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, UpdatedAt: store.Time{Time: now}, ID: id,
		})
	})
	git.sha, git.message = "fff000", "new"
	if err := d.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h := lastHead(t, d.Store, id); h != "fff000" {
		t.Fatalf("last head = %q", h)
	}
	if n := len(deploymentsOf(t, d.Store, id)); n != 0 {
		t.Fatalf("%d deployments", n)
	}
}

func TestPushWithAutoDeployOffRecordsTheHead(t *testing.T) {
	d, _ := newDeps(t)
	id := repoService(t, d.Store)
	s := service.Defaults(service.KindRepo)
	s.Source.Repo, s.Source.Branch, s.AutoDeploy = "bigint/shop", "main", false
	raw, _ := json.Marshal(s)
	write(t, d.Store, func(q *db.Queries) error {
		return q.SetServiceSettings(context.Background(), db.SetServiceSettingsParams{Settings: raw, UpdatedAt: store.Time{Time: now}, ID: id})
	})
	if code := push(t, d, "", "abc999", "ship it"); code != http.StatusAccepted {
		t.Fatalf("code = %d", code)
	}
	if h := lastHead(t, d.Store, id); h != "abc999" {
		t.Fatalf("last head = %q", h)
	}
	if n := len(deploymentsOf(t, d.Store, id)); n != 0 {
		t.Fatalf("%d deployments", n)
	}
}

func TestManifest(t *testing.T) {
	m := Manifest("https://203.0.113.5/", "meridian-abc")
	if m.HookAttributes.URL != "https://203.0.113.5/github/webhook" || m.RedirectURL != "https://203.0.113.5/github/callback" ||
		m.DefaultPermissions["contents"] != "read" || m.DefaultPermissions["metadata"] != "read" ||
		len(m.DefaultEvents) != 1 || m.DefaultEvents[0] != "push" || m.Public {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestState(t *testing.T) {
	key := []byte("k")
	s := NewState(key, now)
	if !CheckState(key, s, now.Add(59*time.Minute)) {
		t.Fatal("a fresh state was refused")
	}
	if CheckState(key, s, now.Add(61*time.Minute)) || CheckState([]byte("other"), s, now) || CheckState(key, s+"0", now) {
		t.Fatal("a stale, foreign or changed state was accepted")
	}
}

func TestCallbackKeepsTheApp(t *testing.T) {
	st := storetest.NewMigrated(t)
	v, err := vault.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/app-manifests/c0de/conversions" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(201)
		w.Write([]byte(`{"id":42,"slug":"meridian-x","pem":"KEY","webhook_secret":"ws"}`))
	}))
	defer gh.Close()
	var applied App
	c := &Callback{Store: st, Vault: v, HTTP: gh.Client(), APIURL: gh.URL, WebURL: "https://github.com", StateKey: []byte("k"),
		Now: func() time.Time { return now }, Apply: func(_ context.Context, a App) { applied = a }}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "/github/callback?code=c0de&state="+NewState([]byte("k"), now), nil))
	if w.Code != 303 || w.Header().Get("Location") != "https://github.com/apps/meridian-x/installations/new" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Location"))
	}
	got, err := LoadApp(context.Background(), st, v)
	if err != nil || got != (App{ID: 42, Slug: "meridian-x", PrivateKey: "KEY", WebhookSecret: "ws"}) || applied != got {
		t.Fatalf("app = %+v, %v; applied %+v", got, err, applied)
	}
	w = httptest.NewRecorder()
	c.ServeHTTP(w, httptest.NewRequest("GET", "/github/callback?code=c0de&state=1.bad", nil))
	if w.Code != 400 {
		t.Fatalf("bad state: %d", w.Code)
	}
}
