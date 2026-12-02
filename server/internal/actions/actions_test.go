package actions

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/tunnels"
)

var ada = auth.User{ID: 1, Name: "Ada", EmailAddress: "ada@example.com"}

// fakeGit is a repository in memory: files on the default branch, and what
// was written, branched and proposed.
type fakeGit struct {
	githost.Host // only HeadSHA and CommitURL are used
	mu           sync.Mutex
	files        map[string]string
	written      map[string]string
	messages     map[string]string // path -> the message of its last write
	pulls        []struct{ Title, Body string }
	dispatches   int
	log          []string             // every write, in order: "path=content"
	commits      []githost.Commit     // what Commits answers, newest first
	parent       string               // what ParentSHA answers
	atParent     map[string]string    // files at parent, when not as on the branch
	afterWrite   func(content string) // called after each write, unlocked
}

func (f *fakeGit) File(_ context.Context, _ githost.Repo, path, ref string) (*githost.Content, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.atParent[path]; ok && ref != "" && ref == f.parent {
		return &githost.Content{Content: c, SHA: "parent-" + path}, nil
	}
	if c, ok := f.files[path]; ok {
		return &githost.Content{Content: c, SHA: "sha-" + path}, nil
	}
	return nil, githost.ErrNotFound
}

func (f *fakeGit) WriteFile(_ context.Context, _ githost.Repo, path, content, message, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.written == nil {
		f.written = map[string]string{}
		f.messages = map[string]string{}
	}
	f.written[path] = content
	f.messages[path] = message
	f.log = append(f.log, path+"="+content)
	if f.files != nil {
		f.files[path] = content
	}
	if hook := f.afterWrite; hook != nil {
		f.mu.Unlock()
		hook(content)
		f.mu.Lock()
	}
	return "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil
}

func (f *fakeGit) ParentSHA(context.Context, githost.Repo, string) (string, error) {
	return f.parent, nil
}
func (f *fakeGit) Commits(context.Context, githost.Repo, string, int) ([]githost.Commit, error) {
	return f.commits, nil
}
func (f *fakeGit) CreateBranch(context.Context, githost.Repo, string, string) error { return nil }
func (f *fakeGit) CreatePullRequest(_ context.Context, _ githost.Repo, _, title, body string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls = append(f.pulls, struct{ Title, Body string }{title, body})
	return len(f.pulls), "https://github.com/example/infra/pull/1", nil
}
func (f *fakeGit) PutSecret(context.Context, githost.Repo, string, string) error { return nil }
func (f *fakeGit) DispatchWorkflow(context.Context, githost.Repo, string, map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dispatches++
	return nil
}
func (f *fakeGit) HeadSHA(context.Context, githost.Repo) (string, error) {
	return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
}
func (f *fakeGit) CommitURL(fullName, sha string) string {
	return "https://github.com/" + fullName + "/commit/" + sha
}

var clock = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

func newActions(t *testing.T, version string) (*Actions, *fakeGit) {
	t.Helper()
	git := &fakeGit{}
	return &Actions{
		Store: storetest.NewFromV01Synced(t), Git: git, Reader: git, KajiVersion: version,
		Parser: appconfigs.Parser{}, Now: func() time.Time { return clock },
	}, git
}

func infra(t *testing.T, a *Actions) db.Project {
	t.Helper()
	p, err := db.New(a.Store.ReadDB()).GetProject(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProposeWorkflowRunsKaji(t *testing.T) {
	for _, tc := range []struct{ version, url string }{
		{"v0.3.0", `KAJI_VERSION: "v0.3.0"`},
		{"dev", `KAJI_VERSION: "latest"`},
	} {
		a, git := newActions(t, tc.version)
		if _, err := a.ProposeWorkflow(context.Background(), infra(t, a), ada); err != nil {
			t.Fatal(err)
		}
		if len(git.pulls) != 1 {
			t.Fatalf("%s: pull requests = %+v", tc.version, git.pulls)
		}
		pr := git.pulls[0]
		if pr.Title != "ci: deploy with Kaji when a version file changes" {
			t.Errorf("%s: title %q", tc.version, pr.Title)
		}
		for _, want := range []string{"KAJI_SSH_KEY", "REGISTRY_PASSWORD", "kaji deploy"} {
			if !strings.Contains(pr.Body, want) {
				t.Errorf("%s: body lacks %q: %s", tc.version, want, pr.Body)
			}
		}
		if strings.Contains(strings.ToLower(pr.Body), "kamal") {
			t.Errorf("%s: body names Kamal: %s", tc.version, pr.Body)
		}
		content := git.written[WorkflowPath]
		if !strings.Contains(content, tc.url) || !strings.Contains(content, "kaji deploy") {
			t.Errorf("%s: workflow lacks %q:\n%s", tc.version, tc.url, content)
		}
	}
}

func TestAccessoriesOnlyConfigIsNotDeployed(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE apps SET kind = 'accessories' WHERE id = 2`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Deploy(context.Background(), 2, "v2", ada)
	var refused *Refused
	if !errors.As(err, &refused) || refused.Message != "blog only runs accessories: start them with kaji accessory up, not a deploy" {
		t.Fatalf("err = %v", err)
	}
}

func shopDraft(kind, destination string) *Draft {
	return &Draft{
		ProjectID: 1, Service: "shop", SourceRepo: "acme/Shop", Kind: kind, Hostname: "store.example.com",
		ServerIDs: []int64{3, 1}, Destination: destination, Registry: "ghcr.io", Version: "v1",
	}
}

func files(d *Draft) map[string]string {
	out := map[string]string{}
	for _, f := range d.FileList() {
		out[f.Path] = f.Content
	}
	return out
}

func TestNewAppConfigsLoad(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	t.Run("without a destination", func(t *testing.T) {
		d := shopDraft("node", "")
		ok, err := a.Validate(context.Background(), d)
		if err != nil || !ok {
			t.Fatalf("validate: %v %v", err, d.Errors())
		}
		fs := files(d)
		if len(fs) != 2 || fs["deploy/shop.version"] != "v1\n" {
			t.Fatalf("files = %v", fs)
		}
		if text := fs["deploy/shop.yml"]; strings.Contains(text, "Meridian fills these in") || !strings.HasPrefix(text, "# shop: a Next.js app (standalone output)\n# Generated by Meridian.") || !strings.Contains(text, "edit it like any Kaji config.\napp: shop\n") {
			t.Errorf("the config's header:\n%s", text)
		}
		cfg, err := appconfig.Load(fs, "deploy/shop.yml", "")
		if err != nil {
			t.Fatalf("%v\n%s", err, fs["deploy/shop.yml"])
		}
		web := cfg.Roles[0]
		if cfg.App != "shop" || cfg.Image != "ghcr.io/acme/shop" || web.Port != 3000 || strings.Join(web.Hosts, " ") != "web-1.example.com web-2.example.com" {
			t.Errorf("config = %+v, web = %+v", cfg, web)
		}
		if got := cfg.Hostnames(); len(got) != 1 || got[0] != "store.example.com" {
			t.Errorf("hostnames = %v", got)
		}
		if cfg.Registry.Password != "REGISTRY_PASSWORD" || len(cfg.Env.Secret) != 0 {
			t.Errorf("registry %+v, env %+v", cfg.Registry, cfg.Env)
		}
	})
	t.Run("a Rails app in a destination", func(t *testing.T) {
		d := shopDraft("rails", "production")
		ok, err := a.Validate(context.Background(), d)
		if err != nil || !ok {
			t.Fatalf("validate: %v %v", err, d.Errors())
		}
		fs := files(d)
		if _, ok := fs["deploy/shop.production.yml"]; !ok || fs["deploy/shop.production.version"] != "v1\n" {
			t.Fatalf("files = %v", fs)
		}
		cfg, err := appconfig.Load(fs, "deploy/shop.yml", "production")
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, fs["deploy/shop.yml"], fs["deploy/shop.production.yml"])
		}
		if got := cfg.Hostnames(); len(got) != 1 || got[0] != "store.example.com" {
			t.Errorf("hostnames = %v", got)
		}
		if strings.Join(cfg.Roles[0].Hosts, " ") != "web-1.example.com web-2.example.com" || cfg.Roles[0].Port != 80 {
			t.Errorf("web = %+v", cfg.Roles[0])
		}
		if len(cfg.Env.Secret) != 1 || cfg.Env.Secret[0] != "SECRET_KEY_BASE" {
			t.Errorf("env = %+v", cfg.Env)
		}
		for _, step := range d.ManualSteps() {
			if strings.Contains(strings.ToLower(step), "kamal") {
				t.Errorf("step names Kamal: %q", step)
			}
		}
	})
}

type rejecting struct{}

func (rejecting) Parse(_ context.Context, _ map[string]string, entries []appconfigs.Entry) ([]appconfigs.Result, error) {
	return []appconfigs.Result{{Path: entries[0].Path, Error: &store.ConfigError{Class: appconfigs.ErrorClass, Message: "servers.web: boom"}}}, nil
}

func TestNewAppRejectedConfig(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	a.Parser = rejecting{}
	d := shopDraft("node", "")
	ok, err := a.Validate(context.Background(), d)
	if err != nil || ok {
		t.Fatalf("validate: %v %v", ok, err)
	}
	if got := d.Errors()["base"]; len(got) != 1 || got[0] != "The generated config is invalid: servers.web: boom" {
		t.Fatalf("base = %q", got)
	}
}

// edgeWorld is a world where project 1 has a tunnel with a connector on web-1.
func edgeWorld(p db.Project) *tunnels.World {
	return &tunnels.World{
		Projects: map[int64]db.Project{p.ID: p},
		Apps: []db.App{{
			ID: 9, ProjectID: p.ID, Service: "edge", ConfigPath: "deploy/edge.yml", Kind: "accessories",
			Accessories: store.Accessories{{
				Name: "cloudflared-web-1", Service: "edge-cloudflared-web-1", Image: tunnels.ConnectorImage,
				Hosts: []string{"web-1.example.com"}, Secrets: []string{tunnels.Secret},
			}},
		}},
	}
}

func TestNewAppTunnelRoutesToTorii(t *testing.T) {
	p := db.Project{ID: 1, Name: "Infra", RepoFullName: "example/infra", DefaultBranch: "main", ConfigGlobs: store.Strings{"deploy/*.yml"}}
	d := shopDraft("static", "")
	d.project, d.world = &p, edgeWorld(p)
	d.servers = []db.Server{{ID: 3, Name: "web-1.example.com", Hostname: "web-1.example.com"}}
	body := d.pullRequestBody()
	if !strings.Contains(body, "add a route for store.example.com to http://torii:80 on the tunnel") {
		t.Errorf("body lacks the route to Torii:\n%s", body)
	}
	if !strings.Contains(body, "REGISTRY_PASSWORD") || strings.Contains(strings.ToLower(body), "kamal") {
		t.Errorf("body:\n%s", body)
	}
	cfg, err := appconfig.Load(files(d), "deploy/shop.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Roles[0].HTTP.LogRequestHeaders; strings.Join(got, " ") != "Cf-Connecting-Ip Cf-Ipcountry Cf-Ray" {
		t.Errorf("logged headers = %v", got)
	}
}

// The connector change is read back from Git and checked with appconfig.
func TestCheckConnectors(t *testing.T) {
	a, git := newActions(t, "v0.3.0")
	p := infra(t, a)
	w := edgeWorld(p)
	git.files = map[string]string{"deploy/edge.yml": w.NewSetup(p, []string{"web-1.example.com"}).EdgeConfig()}
	tun := w.For(p.ID)
	if tun == nil {
		t.Fatal("no tunnel")
	}

	c := tunnels.NewConnectorChange(tun, []string{"web-1.example.com", "web-2.example.com"})
	problems, err := a.CheckConnectors(context.Background(), c)
	if err != nil || len(problems) > 0 {
		t.Fatalf("problems %v, err %v\n%s", problems, err, c.Content())
	}

	a.Parser = rejecting{}
	c = tunnels.NewConnectorChange(tun, []string{"web-1.example.com", "web-2.example.com"})
	problems, err = a.CheckConnectors(context.Background(), c)
	if err != nil || len(problems) != 1 || problems[0] != "The change makes the config invalid: servers.web: boom" {
		t.Fatalf("problems %q, err %v", problems, err)
	}
}

// An app or destination name Kaji wouldn't take is the field's problem, not
// the generated config's.
func TestNewAppNamesAreKajiNames(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	d := shopDraft("node", "_eu")
	d.Service = "my_shop"
	if ok, err := a.Validate(context.Background(), d); err != nil || ok {
		t.Fatalf("validate: %v %v", ok, err)
	}
	if got := d.Errors(); len(got["service"]) != 1 || got["service"][0] != "must be lowercase letters, digits or -, at most 40" || len(got["destination"]) != 1 {
		t.Fatalf("errors = %v", got)
	}
}

// A destination may hold underscores, as Kaji's destination rule allows, and
// the configs New app writes for one load.
func TestNewAppUnderscoreDestination(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	d := shopDraft("node", "eu_west")
	if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
		t.Fatalf("validate: %v %v", err, d.Errors())
	}
	fs := files(d)
	cfg, err := appconfig.Load(fs, "deploy/shop.yml", "eu_west")
	if err != nil {
		t.Fatalf("%v\n%v", err, fs)
	}
	if cfg.Destination != "eu_west" {
		t.Errorf("destination = %q", cfg.Destination)
	}
}

// A project whose configs end in .yaml gets a .yaml overlay, which is the one
// Kaji reads.
func TestNewAppYAMLOverlay(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE projects SET config_globs = '["config/*.yaml"]' WHERE id = 1`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	d := shopDraft("node", "production")
	if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
		t.Fatalf("validate: %v %v", err, d.Errors())
	}
	fs := files(d)
	if _, ok := fs["config/shop.production.yaml"]; !ok {
		t.Fatalf("files = %v", fs)
	}
	if _, err := appconfig.Load(fs, "config/shop.yaml", "production"); err != nil {
		t.Fatal(err)
	}
}

// New app takes exactly the destinations Kaji takes.
func TestDestinationFormatIsKajis(t *testing.T) {
	for _, d := range []string{"production", "eu_west", "eu-west-1", "a", "_eu", "-eu", "Prod", "eu.west", "eu west", strings.Repeat("a", 40), strings.Repeat("a", 41)} {
		if got, want := destinationFormat.MatchString(d), appconfig.ValidDestination(d); got != want {
			t.Errorf("%q: New app %v, Kaji %v", d, got, want)
		}
	}
}

// nodesWeb is the fixture with project 1 deployed by nodes and web ·
// production's version file holding v42.
func nodesWeb(t *testing.T) (*Actions, *fakeGit) {
	t.Helper()
	a, git := newActions(t, "v0.3.0")
	git.files = map[string]string{"deploy/web.production.version": "v42\n"}
	err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE projects SET deploy_mode = 'nodes' WHERE id = 1`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return a, git
}

type redeployRow struct {
	kind, version, commit, status string
	actor                         sql.NullInt64
	conclusion                    sql.NullString
	created                       store.Time
}

func redeployRows(t *testing.T, a *Actions, appID int64) []redeployRow {
	t.Helper()
	rows, err := a.Store.ReadDB().Query(`SELECT kind, version, commit_sha, status, actor_id, conclusion, created_at FROM deploys WHERE app_id = ? ORDER BY id`, appID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []redeployRow
	for rows.Next() {
		var r redeployRow
		if err := rows.Scan(&r.kind, &r.version, &r.commit, &r.status, &r.actor, &r.conclusion, &r.created); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func redeploys(t *testing.T, a *Actions, appID int64) int {
	t.Helper()
	var n int
	if err := a.Store.ReadDB().QueryRow(`SELECT redeploys FROM apps WHERE id = ?`, appID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRedeployNodesBumpsCounter(t *testing.T) {
	a, git := nodesWeb(t)
	done, err := a.Redeploy(context.Background(), 3, ada)
	if err != nil || done != (Done{Version: "v42", Nodes: true}) {
		t.Fatalf("Redeploy = %+v, %v", done, err)
	}
	if git.dispatches != 0 {
		t.Errorf("%d workflow dispatches, want none", git.dispatches)
	}
	if n := redeploys(t, a, 3); n != 1 {
		t.Errorf("redeploys = %d, want 1", n)
	}
	rows := redeployRows(t, a, 3)
	var got *redeployRow
	for i := range rows {
		if rows[i].commit == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
			got = &rows[i]
		}
	}
	if got == nil || got.kind != "redeploy" || got.version != "v42" || got.status != "pending" ||
		got.actor.Int64 != ada.ID || !got.created.Time.Equal(clock) {
		t.Fatalf("deploys = %+v, want a pending redeploy of v42 at the head, made now", rows)
	}
	var action string
	if err := a.Store.ReadDB().QueryRow(`SELECT action FROM events ORDER BY id DESC LIMIT 1`).Scan(&action); err != nil || action != "app.redeploy" {
		t.Errorf("newest event = %q, %v", action, err)
	}

	// Again at the same head: the deploy there starts over, made now, and the
	// counter moves on.
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE deploys SET status = 'completed', conclusion = 'success' WHERE app_id = 3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	later := clock.Add(time.Minute)
	a.Now = func() time.Time { return later }
	if _, err := a.Redeploy(context.Background(), 3, ada); err != nil {
		t.Fatal(err)
	}
	if n := redeploys(t, a, 3); n != 2 {
		t.Errorf("redeploys = %d, want 2", n)
	}
	for _, r := range redeployRows(t, a, 3) {
		if r.commit == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" &&
			(r.status != "pending" || r.conclusion.Valid || !r.created.Time.Equal(later) || r.kind != "redeploy") {
			t.Errorf("second redeploy = %+v, want pending again, made at %v", r, later)
		}
	}
}

func TestRedeployNodesNeedsAServer(t *testing.T) {
	a, git := nodesWeb(t)
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM assignments WHERE app_id = 3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	deploys := len(redeployRows(t, a, 3))
	_, err := a.Redeploy(context.Background(), 3, ada)
	var refused *Refused
	if !errors.As(err, &refused) || refused.Message != "web · production has no server assigned" {
		t.Fatalf("err = %v", err)
	}
	if n := redeploys(t, a, 3); n != 0 || len(redeployRows(t, a, 3)) != deploys || git.dispatches != 0 {
		t.Errorf("redeploys %d, deploys %d (was %d), dispatches %d: want nothing written", n, len(redeployRows(t, a, 3)), deploys, git.dispatches)
	}
}

func TestRedeployCIStillDispatches(t *testing.T) {
	a, git := newActions(t, "v0.3.0")
	git.files = map[string]string{"deploy/web.production.version": "v42\n"}
	done, err := a.Redeploy(context.Background(), 3, ada)
	if err != nil || done != (Done{Version: "v42"}) {
		t.Fatalf("Redeploy = %+v, %v", done, err)
	}
	if git.dispatches != 1 || redeploys(t, a, 3) != 0 {
		t.Errorf("dispatches %d, redeploys %d: want 1 and 0", git.dispatches, redeploys(t, a, 3))
	}
}

func TestDeployNodesClaimsTheDeploySyncMade(t *testing.T) {
	a, _ := nodesWeb(t)
	// A sync read the commit before the deploy was recorded.
	commit := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	synced := clock.Add(-time.Second)
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		// A node already took it up.
		_, err := tx.Exec(`INSERT INTO deploys (app_id, kind, version, commit_sha, status, created_at, updated_at) VALUES (3, 'deploy', 'v43', ?, 'in_progress', ?, ?)`,
			commit, store.Time{Time: synced}, store.Time{Time: synced})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	done, err := a.Deploy(context.Background(), 3, "v43", ada)
	if err != nil || done != (Done{Version: "v43", Nodes: true}) {
		t.Fatalf("Deploy = %+v, %v", done, err)
	}
	rows := redeployRows(t, a, 3)
	var claimed []redeployRow
	for _, r := range rows {
		if r.commit == commit {
			claimed = append(claimed, r)
		}
	}
	if len(claimed) != 1 || claimed[0].actor.Int64 != ada.ID || claimed[0].kind != "deploy" ||
		claimed[0].status != "in_progress" || !claimed[0].created.Time.Equal(synced) {
		t.Errorf("deploys at the commit = %+v; want one, Ada's, still in_progress and made at %v", claimed, synced)
	}
}

func TestDeployClaimsTheRowWhateverTheMode(t *testing.T) {
	// The project switched from ci to nodes, and a sync made the deploy,
	// while this CI-mode action was committing.
	a, _ := newActions(t, "v0.3.0")
	commit := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO deploys (app_id, kind, version, commit_sha, status, created_at, updated_at) VALUES (3, 'deploy', 'v43', ?, 'pending', ?, ?)`,
			commit, store.Time{Time: clock}, store.Time{Time: clock})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	done, err := a.Deploy(context.Background(), 3, "v43", ada)
	if err != nil || done != (Done{Version: "v43"}) {
		t.Fatalf("Deploy = %+v, %v", done, err)
	}
	var n int
	var actor sql.NullInt64
	if err := a.Store.ReadDB().QueryRow(`SELECT count(*), max(actor_id) FROM deploys WHERE app_id = 3 AND commit_sha = ?`, commit).Scan(&n, &actor); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor.Int64 != ada.ID {
		t.Errorf("%d deploys at the commit, actor %+v; want one, Ada's", n, actor)
	}
}

func TestNodesVersionCommitsSkipCI(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes bool
	}{{"ci", false}, {"nodes", true}} {
		t.Run(tc.name, func(t *testing.T) {
			a, git := newActions(t, "v0.3.0")
			if tc.nodes {
				a, git = nodesWeb(t)
			}
			if _, err := a.Deploy(context.Background(), 3, "v43", ada); err != nil {
				t.Fatal(err)
			}
			msg := git.messages["deploy/web.production.version"]
			if got := strings.Contains(msg, "[skip ci]"); got != tc.nodes {
				t.Errorf("message %q: has [skip ci] %v, want %v", msg, got, tc.nodes)
			}
			if !strings.HasPrefix(msg, "deploy(web-production): v43\n") || !strings.HasSuffix(msg, Trailer(ada)) {
				t.Errorf("message %q: want the subject first and the trailer last", msg)
			}
		})
	}
}

func imageDraft() *Draft {
	return &Draft{
		ProjectID: 1, Service: "hello", Kind: "image", Image: "ghcr.io/acme/web", AppPort: "8080", Hostname: "web.example.com",
		ServerIDs: []int64{1}, Version: "1.4.2",
	}
}

func setNodesMode(t *testing.T, a *Actions) {
	t.Helper()
	err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE projects SET deploy_mode = 'nodes' WHERE id = 1`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNewAppImageKind(t *testing.T) {
	if Kinds[0] != "image" {
		t.Fatalf("kinds = %v", Kinds)
	}
	for _, mode := range []string{"ci", "nodes"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := newActions(t, "v0.3.0")
			if mode == "nodes" {
				setNodesMode(t, a)
			}
			d := imageDraft()
			ok, err := a.Validate(context.Background(), d)
			if err != nil || !ok {
				t.Fatalf("validate: %v %v", err, d.Errors())
			}
			fs := files(d)
			if fs["deploy/hello.version"] != "1.4.2\n" || len(fs) != 2 {
				t.Fatalf("files = %v", fs)
			}
			cfg, err := appconfig.Load(fs, "deploy/hello.yml", "")
			if err != nil {
				t.Fatalf("%v\n%s", err, fs["deploy/hello.yml"])
			}
			if cfg.Image != "ghcr.io/acme/web" || cfg.Roles[0].Port != 8080 || cfg.Labels["meridian.kind"] != "image" {
				t.Errorf("config = %+v", cfg)
			}
			if _, ok := cfg.Labels["meridian.source_repo"]; ok || strings.Contains(fs["deploy/hello.yml"], "meridian.source") || strings.Contains(fs["deploy/hello.yml"], "registry:") {
				t.Errorf("config names a source repository or registry:\n%s", fs["deploy/hello.yml"])
			}
			if got := cfg.Hostnames(); len(got) != 1 || got[0] != "web.example.com" {
				t.Errorf("hostnames = %v", got)
			}
			body := strings.ToLower(d.pullRequestBody() + "\n" + strings.Join(d.ManualSteps(), "\n") + "\n" + d.Instructions())
			for _, bad := range []string{"dockerfile", "build", "source repo", "workflow", "kamal"} {
				if strings.Contains(body, bad) {
					t.Errorf("the pull request mentions %q:\n%s", bad, body)
				}
			}
			if mode == "nodes" && strings.Contains(body, " ci") {
				t.Errorf("a nodes project's pull request mentions CI:\n%s", body)
			}
		})
	}
}

func TestNewAppNodesBodyHasNoCI(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	setNodesMode(t, a)
	d := shopDraft("rails", "")
	if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
		t.Fatalf("validate: %v %v", err, d.Errors())
	}
	body := d.pullRequestBody()
	if strings.Contains(body, "CI") || strings.Contains(body, "workflow") {
		t.Errorf("body mentions CI:\n%s", body)
	}
	a, _ = newActions(t, "v0.3.0")
	d = shopDraft("rails", "")
	if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
		t.Fatalf("validate: %v %v", err, d.Errors())
	}
	if !strings.Contains(d.pullRequestBody(), "have its CI push") {
		t.Errorf("a ci project's body lost its CI notes:\n%s", d.pullRequestBody())
	}
}

func TestNewAppImageNeedsPort(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	d := imageDraft()
	d.AppPort = ""
	ok, err := a.Validate(context.Background(), d)
	if err != nil || ok {
		t.Fatalf("validate: %v %v", ok, err)
	}
	if got := d.Errors()["app_port"]; len(got) != 1 || got[0] != "can't be blank" {
		t.Fatalf("errors = %v", d.Errors())
	}
	if len(d.Errors()["source_repo"]) != 0 {
		t.Errorf("an image needs no source repository: %v", d.Errors())
	}
}

func TestNewAppImageRejectsTag(t *testing.T) {
	a, _ := newActions(t, "v0.3.0")
	for _, image := range []string{"ghcr.io/acme/web:1.4", "ghcr.io/acme/web@sha256:abc", "web:latest"} {
		d := imageDraft()
		d.Image = image
		ok, err := a.Validate(context.Background(), d)
		if err != nil || ok {
			t.Fatalf("%s: validate: %v %v", image, ok, err)
		}
		if got := d.Errors()["image"]; len(got) != 1 || !strings.Contains(got[0], "tag or digest") {
			t.Errorf("%s: errors = %v", image, d.Errors())
		}
	}
	for _, image := range []string{"localhost:5000/web:1", "-x/web", "a..b/web", "ghcr.io/acme/web_"} {
		d := imageDraft()
		d.Image = image
		if ok, err := a.Validate(context.Background(), d); err != nil || ok || len(d.Errors()["image"]) != 1 {
			t.Errorf("%s: %v %v", image, err, d.Errors())
		}
	}
	for _, image := range []string{"localhost:5000/web", "ghcr.io/acme/my_app-v2.x", "nginx", "ghcr.io/acme/web"} {
		d := imageDraft()
		d.Image = image
		if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
			t.Errorf("%s: %v %v", image, err, d.Errors())
		}
	}
	d := imageDraft()
	d.Image = ""
	if ok, _ := a.Validate(context.Background(), d); ok || d.Errors()["image"][0] != "can't be blank" {
		t.Errorf("errors = %v", d.Errors())
	}
}

func TestNewAppImageRepositoryIsLowerCase(t *testing.T) {
	// Docker refuses a repository with capitals; a registry host is a
	// hostname, so its case doesn't matter.
	a, _ := newActions(t, "v0.3.0")
	for image, valid := range map[string]bool{
		"ghcr.io/Acme/web": false, "Nginx": false, "ghcr.io/acme/Web": false, "Acme/web": false,
		"GHCR.io/acme/web": true, "Registry.Example.com:5000/acme/web": true,
	} {
		d := imageDraft()
		d.Image = image
		ok, err := a.Validate(context.Background(), d)
		if err != nil || ok != valid {
			t.Errorf("%s: valid = %v, want %v (%v)", image, ok, valid, d.Errors())
		}
	}
}

// eventDetails is the newest event's action, actor and details.
func newestEvent(t *testing.T, a *Actions) (string, sql.NullInt64, store.Details) {
	t.Helper()
	var action string
	var actor sql.NullInt64
	var details store.Details
	if err := a.Store.ReadDB().QueryRow(`SELECT action, actor_id, details FROM events ORDER BY id DESC LIMIT 1`).Scan(&action, &actor, &details); err != nil {
		t.Fatal(err)
	}
	return action, actor, details
}

func onPush(t *testing.T, a *Actions, appID int64) bool {
	t.Helper()
	var on bool
	if err := a.Store.ReadDB().QueryRow(`SELECT deploy_on_push FROM apps WHERE id = ?`, appID).Scan(&on); err != nil {
		t.Fatal(err)
	}
	return on
}

func TestDeployBuiltCommitsWithoutActor(t *testing.T) {
	a, git := nodesWeb(t)
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE apps SET build_on_push = 1, deploy_on_push = 1 WHERE id = 3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	done, err := a.DeployBuilt(context.Background(), 3, "abc1234")
	if err != nil || done != (Done{Version: "abc1234", Nodes: true}) {
		t.Fatalf("DeployBuilt = %+v, %v", done, err)
	}
	if got := git.written["deploy/web.production.version"]; got != "abc1234\n" {
		t.Errorf("version file = %q", got)
	}
	msg := git.messages["deploy/web.production.version"]
	if !strings.HasPrefix(msg, "deploy(web-production): abc1234\n") || !strings.Contains(msg, "[skip ci]") || strings.Contains(msg, "Meridian-Actor") {
		t.Errorf("message %q: want the deploy subject and [skip ci], with no actor", msg)
	}
	var found *redeployRow
	rows := redeployRows(t, a, 3)
	for i := range rows {
		if rows[i].commit == "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
			found = &rows[i]
		}
	}
	if found == nil || found.kind != "deploy" || found.version != "abc1234" || found.actor.Valid || found.status != "pending" {
		t.Fatalf("deploys = %+v, want a pending deploy of abc1234 with no actor", rows)
	}
	action, actor, details := newestEvent(t, a)
	if action != "app.deploy" || actor.Valid || details["by"] != "Meridian" || details["version"] != "abc1234" {
		t.Errorf("event = %s by %+v, %v; want app.deploy by Meridian", action, actor, details)
	}
}

func TestDeployBuiltSameTagIsNoop(t *testing.T) {
	a, git := nodesWeb(t)
	git.files["deploy/web.production.version"] = "abc1234\n"
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE apps SET build_on_push = 1, deploy_on_push = 1 WHERE id = 3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	deploys := len(redeployRows(t, a, 3))
	done, err := a.DeployBuilt(context.Background(), 3, "abc1234")
	if err != nil || done != (Done{}) {
		t.Fatalf("DeployBuilt = %+v, %v; want nothing done and no error", done, err)
	}
	if len(git.written) != 0 || len(redeployRows(t, a, 3)) != deploys {
		t.Errorf("written %v, deploys %d (was %d): want nothing", git.written, len(redeployRows(t, a, 3)), deploys)
	}
}

func TestRollBackTurnsOffDeployOnPush(t *testing.T) {
	for _, mode := range []string{"nodes", "ci"} {
		t.Run(mode, func(t *testing.T) {
			a, git := nodesWeb(t)
			if mode == "ci" {
				if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE apps SET build_on_push = 1, deploy_on_push = 1 WHERE id IN (3, 4)`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			// Release 4 (v42, cccc…) is web · production's newest.
			git.commits = []githost.Commit{{SHA: strings.Repeat("c", 40)}}
			git.parent = strings.Repeat("b", 40)
			git.files["deploy/web.production.version"] = "v41\n"
			done, err := a.RollBack(context.Background(), 3, 4, ada)
			if err != nil || done.Version != "v41" {
				t.Fatalf("RollBack = %+v, %v", done, err)
			}
			action, _, details := newestEvent(t, a)
			if action != "app.rollback" {
				t.Fatalf("newest event = %s", action)
			}
			if mode == "nodes" {
				if onPush(t, a, 3) {
					t.Error("web · production still deploys on push")
				}
				if !pausedAt(t, a, 3).Valid {
					t.Error("the roll back didn't say it paused Deploy on push")
				}
				if v, ok := details["deploy_on_push"]; !ok || v != false {
					t.Errorf("details = %v, want deploy_on_push false", details)
				}
			} else {
				if !onPush(t, a, 3) {
					t.Error("a ci project's roll back changed deploy_on_push")
				}
				if _, ok := details["deploy_on_push"]; ok {
					t.Errorf("details = %v, want no deploy_on_push", details)
				}
			}
			if !onPush(t, a, 4) {
				t.Error("web · staging stopped deploying on push")
			}
		})
	}
}

func TestNewImageBuiltAppStartsWithSwitchesOn(t *testing.T) {
	label := func(t *testing.T, mode string, d *Draft) (string, bool) {
		t.Helper()
		a, _ := newActions(t, "v0.3.0")
		if mode == "nodes" {
			setNodesMode(t, a)
		}
		if ok, err := a.Validate(context.Background(), d); err != nil || !ok {
			t.Fatalf("validate: %v %v", err, d.Errors())
		}
		cfg, err := appconfig.Load(files(d), d.ConfigPath(), d.Destination)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := cfg.Labels[gitsync.BuildOnPushLabel]
		return v, ok
	}
	if v, ok := label(t, "nodes", shopDraft("node", "")); !ok || v != "true" {
		t.Errorf("a nodes project's new app: label %q %v, want true", v, ok)
	}
	if v, ok := label(t, "nodes", shopDraft("rails", "production")); !ok || v != "true" {
		t.Errorf("a nodes project's new app in a destination: label %q %v, want true", v, ok)
	}
	if _, ok := label(t, "ci", shopDraft("node", "")); ok {
		t.Error("a ci project's new app builds on push")
	}
	if _, ok := label(t, "nodes", imageDraft()); ok {
		t.Error("a ready-made image builds on push")
	}
}

func pausedAt(t *testing.T, a *Actions, appID int64) store.NullTime {
	t.Helper()
	var at store.NullTime
	if err := a.Store.ReadDB().QueryRow(`SELECT deploy_paused_at FROM apps WHERE id = ?`, appID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// rolledBackWeb is nodesWeb with Build and Deploy on push on for web ·
// production, ready to roll back release 4 (v42) to v41.
func rolledBackWeb(t *testing.T) (*Actions, *fakeGit) {
	t.Helper()
	a, git := nodesWeb(t)
	if err := a.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE apps SET build_on_push = 1, deploy_on_push = 1 WHERE id = 3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	git.commits = []githost.Commit{{SHA: strings.Repeat("c", 40)}}
	git.parent = strings.Repeat("b", 40)
	git.atParent = map[string]string{"deploy/web.production.version": "v41\n"}
	return a, git
}

// Review Focus #3: after a roll back, a build that finishes deploys nothing.
func TestRollBackThenDeployBuiltWritesNothing(t *testing.T) {
	a, git := rolledBackWeb(t)
	if _, err := a.RollBack(context.Background(), 3, 4, ada); err != nil {
		t.Fatal(err)
	}
	deploys := len(redeployRows(t, a, 3))
	writes := len(git.log)
	done, err := a.DeployBuilt(context.Background(), 3, "abc1234")
	if err != nil || done != (Done{}) {
		t.Fatalf("DeployBuilt = %+v, %v; want nothing", done, err)
	}
	if len(git.log) != writes || len(redeployRows(t, a, 3)) != deploys {
		t.Errorf("writes %v, deploys %d (was %d): want none after the roll back", git.log[writes:], len(redeployRows(t, a, 3)), deploys)
	}
}

// A build's deploy racing a roll back: it lands before the roll back's
// commit or not at all, never after it. Here the build finishes just as the
// roll back has committed and not yet recorded that it paused Deploy on push.
func TestRollBackAndDeployBuiltNeverInterleave(t *testing.T) {
	a, git := rolledBackWeb(t)
	var wg sync.WaitGroup
	var buildErr error
	git.afterWrite = func(content string) {
		if content != "v41\n" {
			return
		}
		git.afterWrite = nil
		wg.Add(1)
		finished := make(chan struct{})
		go func() {
			defer wg.Done()
			defer close(finished)
			_, buildErr = a.DeployBuilt(context.Background(), 3, "abc1234")
		}()
		// Give the build every chance to deploy now, as it could without a lock.
		select {
		case <-finished:
		case <-time.After(200 * time.Millisecond):
		}
	}
	if _, err := a.RollBack(context.Background(), 3, 4, ada); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	git.mu.Lock()
	defer git.mu.Unlock()
	if last := git.log[len(git.log)-1]; last != "deploy/web.production.version=v41\n" {
		t.Fatalf("writes %q: the build's deploy landed after the roll back", git.log)
	}
}
