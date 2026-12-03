package builds

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

// fakeGit is a Git host whose source repos have a head each, or a list of
// commits, and whose tarballs are whatever the test put there. Repos named in unreadable answer
// ErrNotFound.
type fakeGit struct {
	githost.Host

	mu         sync.Mutex
	heads      map[string]string           // repo: head sha of its default branch, a code commit
	commits    map[string][]githost.Commit // repo: its default branch's newest commits; wins over heads
	tarballs   map[string][]byte           // sha: gzip tar
	unreadable map[string]bool
	tarballCtx func(ctx context.Context) // seen by Tarball, when set
}

func newFakeGit() *fakeGit {
	return &fakeGit{heads: map[string]string{}, commits: map[string][]githost.Commit{}, tarballs: map[string][]byte{}, unreadable: map[string]bool{}}
}

func (g *fakeGit) DefaultBranch(_ context.Context, repo githost.Repo) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.unreadable[repo.FullName] {
		return "", &githost.Error{Message: "Not Found", Kind: githost.ErrNotFound}
	}
	return "trunk", nil
}

func (g *fakeGit) BranchCommits(_ context.Context, repo githost.Repo) ([]githost.Commit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if repo.Branch != "trunk" {
		return nil, fmt.Errorf("BranchCommits of branch %q, want the default branch", repo.Branch)
	}
	if commits, ok := g.commits[repo.FullName]; ok {
		return commits, nil
	}
	if head := g.heads[repo.FullName]; head != "" {
		return []githost.Commit{{SHA: head, Message: "Change the code"}}, nil
	}
	return nil, nil
}

func (g *fakeGit) Tarball(ctx context.Context, _ githost.Repo, sha string) (io.ReadCloser, error) {
	g.mu.Lock()
	body, ok := g.tarballs[sha]
	hook := g.tarballCtx
	g.mu.Unlock()
	if hook != nil {
		hook(ctx)
	}
	if !ok {
		return nil, &githost.Error{Message: "Not Found", Kind: githost.ErrNotFound}
	}
	return io.NopCloser(strings.NewReader(string(body))), nil
}

// fixture is a migrated store and vault, and helpers writing the rows Poll
// and the runner read.
type fixture struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	vault *vault.Vault
	git   *fakeGit
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	v, err := vault.New([]byte(strings.Repeat("k", vault.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{
		t: t, ctx: context.Background(), store: storetest.NewMigrated(t), vault: v, git: newFakeGit(),
		now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
	}
}

func (f *fixture) write(fn func(q *db.Queries) error) {
	f.t.Helper()
	if err := f.store.WriteTx(f.ctx, func(tx *sql.Tx) error { return fn(db.New(tx)) }); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if err := f.store.WriteTx(f.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(f.ctx, query, args...)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) ts() store.Time { return store.Time{Time: f.now} }

func (f *fixture) project(name, mode string) int64 {
	f.t.Helper()
	var id int64
	f.write(func(q *db.Queries) error {
		p, err := q.CreateProject(f.ctx, db.CreateProjectParams{
			Name: name, GitHost: "github", RepoFullName: "acme/" + name, DefaultBranch: "main",
			ConfigGlobs: store.Strings{"config/*.yml"}, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		id = p.ID
		return q.SetProjectDeployMode(f.ctx, db.SetProjectDeployModeParams{DeployMode: mode, UpdatedAt: f.ts(), ID: id})
	})
	return id
}

const webConfig = `app: web
image: registry.example.com/acme/web
servers:
  web:
    hosts: [node-1]
registry:
  server: registry.example.com
  username: acme
  password: REGISTRY_PASSWORD
`

// appSpec is one app row.
type appSpec struct {
	project      int64
	service      string
	destination  string
	image        string // default registry.example.com/acme/<service>
	source       string // default acme/<service>-src; "-" for none
	buildOnPush  bool
	deployOnPush bool
	config       string // default webConfig
}

func (f *fixture) app(a appSpec) int64 {
	f.t.Helper()
	if a.image == "" {
		a.image = "registry.example.com/acme/" + a.service
	}
	if a.source == "" {
		a.source = "acme/" + a.service + "-src"
	}
	if a.config == "" {
		a.config = webConfig
	}
	path := "config/" + a.service + ".yml"
	files := store.StringMap{path: a.config}
	if a.destination != "" {
		files["config/"+a.service+"."+a.destination+".yml"] = "{}\n"
	}
	var id int64
	f.write(func(q *db.Queries) (err error) {
		id, err = q.CreateApp(f.ctx, db.CreateAppParams{
			ProjectID: a.project, Service: a.service, ConfigPath: path, Destination: a.destination, Kind: "web",
			Image:      sql.NullString{String: a.image, Valid: true},
			SourceRepo: sql.NullString{String: a.source, Valid: a.source != "-"},
			CreatedAt:  f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		return q.SetAppConfigFiles(f.ctx, db.SetAppConfigFilesParams{ConfigFiles: files, UpdatedAt: f.ts(), ID: id})
	})
	f.exec(`UPDATE apps SET build_on_push = ?, deploy_on_push = ? WHERE id = ?`, a.buildOnPush, a.deployOnPush, id)
	return id
}

func (f *fixture) builds() []db.Build {
	f.t.Helper()
	rows, err := f.store.ReadDB().QueryContext(f.ctx, `SELECT id FROM builds ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []db.Build
	for _, id := range ids {
		out = append(out, f.build(id))
	}
	return out
}

func (f *fixture) build(id int64) db.Build {
	f.t.Helper()
	b, err := db.New(f.store.ReadDB()).GetBuild(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *fixture) poll(projectID int64) {
	f.t.Helper()
	if err := Poll(f.ctx, f.store, f.git, projectID, f.now); err != nil {
		f.t.Fatal(err)
	}
}

func sha(c byte) string { return strings.Repeat(string(c), 40) }

func TestPollQueuesNewHead(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	f.app(appSpec{project: p, service: "web", buildOnPush: true})
	f.git.heads["acme/web-src"] = sha('b')

	f.poll(p)
	f.poll(p) // the same head again queues nothing more

	got := f.builds()
	if len(got) != 1 {
		t.Fatalf("builds = %+v, want one", got)
	}
	b := got[0]
	if b.Status != "queued" || b.CommitSha != sha('b') || b.Tag != "bbbbbbb" || b.Image != "registry.example.com/acme/web" ||
		b.SourceRepo != "acme/web-src" || b.ProjectID != p || !b.CreatedAt.Time.Equal(f.now) {
		t.Fatalf("build = %+v", b)
	}
}

func TestPollSupersedesQueued(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	f.app(appSpec{project: p, service: "web", buildOnPush: true})
	f.git.heads["acme/web-src"] = sha('b')
	f.poll(p)
	f.git.heads["acme/web-src"] = sha('c')
	f.poll(p)

	got := f.builds()
	if len(got) != 2 {
		t.Fatalf("builds = %+v, want two", got)
	}
	if got[0].Status != "cancelled" || got[0].Error.String != "superseded by ccccccc" || !got[0].FinishedAt.Valid {
		t.Fatalf("older build = %+v, want cancelled, superseded by ccccccc", got[0])
	}
	if got[1].Status != "queued" || got[1].CommitSha != sha('c') {
		t.Fatalf("newer build = %+v", got[1])
	}
}

func TestPollSkipsAppsWithoutBuildOnPush(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	f.app(appSpec{project: p, service: "web"})
	f.app(appSpec{project: p, service: "api", buildOnPush: true, source: "-"})
	ci := f.project("legacy", "ci")
	f.app(appSpec{project: ci, service: "worker", buildOnPush: true})
	for _, repo := range []string{"acme/web-src", "acme/api-src", "acme/worker-src"} {
		f.git.heads[repo] = sha('d')
	}

	f.poll(p)
	f.poll(ci)

	if got := f.builds(); len(got) != 0 {
		t.Fatalf("builds = %+v, want none", got)
	}
}

func TestPollUnreadableRepo(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	id := f.app(appSpec{project: p, service: "web", buildOnPush: true})
	f.git.heads["acme/web-src"] = sha('e')
	f.git.unreadable["acme/web-src"] = true

	f.poll(p)

	if got := f.builds(); len(got) != 0 {
		t.Fatalf("builds = %+v, want none", got)
	}
	app, err := db.New(f.store.ReadDB()).GetApp(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !app.BuildProblem.Valid || !strings.Contains(app.BuildProblem.String, "acme/web-src") {
		t.Fatalf("build problem = %+v, want one naming acme/web-src", app.BuildProblem)
	}

	// Readable again: the problem goes and the head is queued.
	f.git.unreadable["acme/web-src"] = false
	f.poll(p)
	if app, _ = db.New(f.store.ReadDB()).GetApp(f.ctx, id); app.BuildProblem.Valid {
		t.Fatalf("build problem = %q, want none", app.BuildProblem.String)
	}
	if got := f.builds(); len(got) != 1 {
		t.Fatalf("builds = %+v, want one", got)
	}
}

func TestPollSkipsMeridiansVersionCommits(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	f.app(appSpec{project: p, service: "web", buildOnPush: true})
	f.git.commits["acme/web-src"] = []githost.Commit{
		{SHA: sha('v'), Message: "deploy(web): bbbbbbb\n\n[skip ci]"},
		{SHA: sha('b'), Message: "Add the checkout"},
	}

	f.poll(p)
	f.poll(p) // the same window again queues nothing more

	got := f.builds()
	if len(got) != 1 || got[0].CommitSha != sha('b') || got[0].Status != "queued" {
		t.Fatalf("builds = %+v, want the code commit queued once", got)
	}
}

func TestPollQueuesNothingWhenEveryCommitSkipsCI(t *testing.T) {
	f := newFixture(t)
	p := f.project("shop", "nodes")
	f.app(appSpec{project: p, service: "web", buildOnPush: true})
	f.git.commits["acme/web-src"] = []githost.Commit{
		{SHA: sha('v'), Message: "deploy(web): bbbbbbb\n\n[skip ci]"},
		{SHA: sha('w'), Message: "rollback(web): aaaaaaa\n\n[skip ci]"},
	}

	f.poll(p)

	if got := f.builds(); len(got) != 0 {
		t.Fatalf("builds = %+v, want none", got)
	}
}
