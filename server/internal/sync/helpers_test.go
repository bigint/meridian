package sync

import (
	"context"
	"database/sql"
	"github.com/bigint/meridian/server/internal/words"
	"io"
	"log/slog"
	"maps"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/githost/githubtest"
	"github.com/bigint/meridian/server/internal/kamalconfig/kamalconfigtest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

const (
	repoName = "example/infra"
	token    = "ghp_test"
)

var headA = strings.Repeat("a", 40)

// clock is a time the test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// world is a project, the fake GitHub holding its repository, and a Syncer
// that reads it with the real client and the real parser.
type world struct {
	t         *testing.T
	ctx       context.Context
	store     *store.Store
	fake      *githubtest.Server
	parser    *kamalconfigtest.CachedRunner
	clock     *clock
	syncer    *Syncer
	projectID int64
	fixture   map[string]string // server/testdata/infra
}

// newWorld is a migrated store with one project (Infra, example/infra, branch
// main, globs deploy/*.yml), a fake holding the fixture at head 40 "a"s, a
// GitHub client in token mode against it, the cached real parser, and a clock.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := worldOn(t, storetest.NewMigrated(t))
	w.writeTx(func(q *db.Queries) error {
		now := store.Time{Time: w.clock.Now()}
		project, err := q.CreateProject(w.ctx, db.CreateProjectParams{
			Name: "Infra", GitHost: "github", RepoFullName: repoName, DefaultBranch: "main",
			ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: now, UpdatedAt: now,
		})
		w.projectID = project.ID
		return err
	})
	return w
}

// worldOn is newWorld over a store that already holds project 1.
func worldOn(t *testing.T, s *store.Store) *world {
	t.Helper()
	fixture, err := githubtest.FilesFromDir(githubtest.InfraDir(t))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{
		t: t, ctx: context.Background(), store: s, fixture: fixture, projectID: 1,
		fake:   githubtest.New(),
		parser: kamalconfigtest.Cached(t),
		clock:  &clock{now: time.Now().UTC().Truncate(time.Second)},
	}
	w.fake.Now = w.clock.Now
	w.fake.PersonalToken = token
	srv := httptest.NewServer(w.fake)
	t.Cleanup(srv.Close)
	gh := githost.NewGitHub(githost.Config{Token: token, APIURL: srv.URL + "/"}, w.clock.Now)
	w.syncer = &Syncer{Store: s, Git: gh, Parser: w.parser, Now: w.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	w.setRepo(nil, headA, nil)
	return w
}

// files is the fixture with changes: a nil value removes the file.
func (w *world) files(changes map[string]*string) map[string]string {
	files := maps.Clone(w.fixture)
	for path, content := range changes {
		if content == nil {
			delete(files, path)
		} else {
			files[path] = *content
		}
	}
	return files
}

func ptr(s string) *string { return &s }

// setRepo serves the fixture with changes at head, with the histories given.
func (w *world) setRepo(changes map[string]*string, head string, history map[string][]githubtest.Commit) {
	w.fake.SetRepo(repoName, githubtest.Repo{Head: head, Files: w.files(changes), History: history})
}

// setFiles serves exactly these files at head.
func (w *world) setFiles(files map[string]string, head string, history map[string][]githubtest.Commit) {
	w.fake.SetRepo(repoName, githubtest.Repo{Head: head, Files: files, History: history})
}

// sync runs Sync and fails the test on an error.
func (w *world) sync(force bool) bool {
	w.t.Helper()
	synced, err := w.syncer.Sync(w.ctx, w.projectID, force)
	if err != nil {
		w.t.Fatalf("Sync: %v", err)
	}
	return synced
}

func (w *world) q() *db.Queries { return db.New(w.store.ReadDB()) }

func (w *world) writeTx(fn func(q *db.Queries) error) {
	w.t.Helper()
	if err := w.store.WriteTx(w.ctx, func(tx *sql.Tx) error { return fn(db.New(tx)) }); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if err := w.store.WriteTx(w.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(w.ctx, query, args...)
		return err
	}); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

func (w *world) project() db.Project {
	w.t.Helper()
	p, err := w.q().GetProject(w.ctx, w.projectID)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) apps() []db.App {
	w.t.Helper()
	apps, err := w.q().ListAppsByProject(w.ctx, w.projectID)
	if err != nil {
		w.t.Fatal(err)
	}
	return apps
}

// app is the project's app with that service and destination.
func (w *world) app(service, destination string) db.App {
	w.t.Helper()
	for _, a := range w.apps() {
		if a.Service == service && a.Destination == destination {
			return a
		}
	}
	w.t.Fatalf("no app %s", words.AppName(service, destination))
	return db.App{}
}

func (w *world) hasApp(service string) bool {
	for _, a := range w.apps() {
		if a.Service == service {
			return true
		}
	}
	return false
}

// count is the number of rows of the query, such as "SELECT count(*) FROM apps".
func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.store.ReadDB().QueryRowContext(w.ctx, query, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	return n
}

// strings is a column of the query's rows, in order.
func (w *world) strings(query string, args ...any) []string {
	w.t.Helper()
	rows, err := w.store.ReadDB().QueryContext(w.ctx, query, args...)
	if err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// versions are the app's releases, newest first.
func (w *world) versions(appID int64) []string {
	w.t.Helper()
	return w.strings(`SELECT version FROM releases WHERE app_id = ? ORDER BY committed_at DESC, id DESC`, appID)
}

// commitsFor counts the commits requests for one path.
func (w *world) commitsFor(path string) int {
	n := 0
	for _, r := range w.fake.Requests() {
		query, _ := url.ParseQuery(r.Query)
		if r.Method == "GET" && r.Path == "/repos/example/infra/commits" && query.Get("path") == path {
			n++
		}
	}
	return n
}
