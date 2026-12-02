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
	pulls        []struct{ Title, Body string }
}

func (f *fakeGit) File(_ context.Context, _ githost.Repo, path, _ string) (*githost.Content, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.files[path]; ok {
		return &githost.Content{Content: c, SHA: "sha-" + path}, nil
	}
	return nil, githost.ErrNotFound
}

func (f *fakeGit) WriteFile(_ context.Context, _ githost.Repo, path, content, _, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.written == nil {
		f.written = map[string]string{}
	}
	f.written[path] = content
	return "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil
}

func (f *fakeGit) ParentSHA(context.Context, githost.Repo, string) (string, error)  { return "", nil }
func (f *fakeGit) CreateBranch(context.Context, githost.Repo, string, string) error { return nil }
func (f *fakeGit) CreatePullRequest(_ context.Context, _ githost.Repo, _, title, body string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls = append(f.pulls, struct{ Title, Body string }{title, body})
	return len(f.pulls), "https://github.com/example/infra/pull/1", nil
}
func (f *fakeGit) PutSecret(context.Context, githost.Repo, string, string) error { return nil }
func (f *fakeGit) DispatchWorkflow(context.Context, githost.Repo, string, map[string]any) error {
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
