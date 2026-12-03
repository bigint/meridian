package desired

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

// fixture is a migrated store, a vault, and helpers that write the rows For
// reads.
type fixture struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	vault *vault.Vault
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	v, err := vault.New([]byte(strings.Repeat("k", vault.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{
		t: t, ctx: context.Background(), store: storetest.NewMigrated(t), vault: v,
		now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
	}
}

func (f *fixture) write(fn func(q *db.Queries) error) {
	f.t.Helper()
	if err := f.store.WriteTx(f.ctx, func(tx *sql.Tx) error { return fn(db.New(tx)) }); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) ts() store.Time { return store.Time{Time: f.now} }

// project makes a project in the deploy mode given.
func (f *fixture) project(name, mode string) int64 {
	f.t.Helper()
	var id int64
	f.write(func(q *db.Queries) error {
		p, err := q.CreateProject(f.ctx, db.CreateProjectParams{
			Name: name, GitHost: "github", RepoFullName: "example/" + name, DefaultBranch: "main",
			ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		id = p.ID
		return q.SetProjectDeployMode(f.ctx, db.SetProjectDeployModeParams{DeployMode: mode, UpdatedAt: f.ts(), ID: id})
	})
	return id
}

func (f *fixture) setMode(projectID int64, mode string) {
	f.t.Helper()
	f.write(func(q *db.Queries) error {
		return q.SetProjectDeployMode(f.ctx, db.SetProjectDeployModeParams{DeployMode: mode, UpdatedAt: f.ts(), ID: projectID})
	})
}

func (f *fixture) server(name, hostname string) int64 {
	f.t.Helper()
	var id int64
	f.write(func(q *db.Queries) (err error) {
		id, err = q.CreateServer(f.ctx, db.CreateServerParams{Name: name, Hostname: hostname, CreatedAt: f.ts(), UpdatedAt: f.ts()})
		return err
	})
	return id
}

// appSpec is one app row and its assignments.
type appSpec struct {
	project     int64
	service     string
	destination string
	configPath  string
	files       map[string]string
	versionPath string
	roles       []string // assigned to server
	server      int64
}

func (f *fixture) app(a appSpec) int64 {
	f.t.Helper()
	if a.configPath == "" {
		a.configPath = "deploy/" + a.service + ".yml"
	}
	var id int64
	f.write(func(q *db.Queries) (err error) {
		vp := sql.NullString{String: a.versionPath, Valid: a.versionPath != ""}
		id, err = q.CreateApp(f.ctx, db.CreateAppParams{
			ProjectID: a.project, Service: a.service, ConfigPath: a.configPath, Destination: a.destination,
			Kind: "other", VersionPath: vp, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		if err := q.SetAppConfigFiles(f.ctx, db.SetAppConfigFilesParams{ConfigFiles: store.StringMap(a.files), UpdatedAt: f.ts(), ID: id}); err != nil {
			return err
		}
		for _, role := range a.roles {
			if err := q.CreateAssignment(f.ctx, db.CreateAssignmentParams{AppID: id, ServerID: a.server, Role: role, CreatedAt: f.ts(), UpdatedAt: f.ts()}); err != nil {
				return err
			}
		}
		return nil
	})
	return id
}

func (f *fixture) release(appID int64, version string, at time.Time) {
	f.t.Helper()
	f.write(func(q *db.Queries) error {
		return q.CreateRelease(f.ctx, db.CreateReleaseParams{
			AppID: appID, Version: version, CommitSha: fmt.Sprintf("%040x", sha1.Sum([]byte(version))),
			CommittedAt: store.Time{Time: at}, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
}

func (f *fixture) secret(projectID int64, name, value string) {
	f.t.Helper()
	nonce, ct, err := f.vault.Seal(projectID, name, value)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(func(q *db.Queries) error {
		return q.UpsertSecretValue(f.ctx, db.UpsertSecretValueParams{
			ProjectID: projectID, Name: name, Nonce: nonce, Ciphertext: ct, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
}

func (f *fixture) report(serverID, projectID int64, key, status string) {
	f.t.Helper()
	f.write(func(q *db.Queries) error {
		return q.UpsertUnitReport(f.ctx, db.UpsertUnitReportParams{
			ServerID: serverID, ProjectID: projectID, UnitKey: key, Version: "v1", Fingerprint: "fp",
			Status: status, ReportedAt: f.ts(),
		})
	})
}

func (f *fixture) deleteProject(id int64) {
	f.t.Helper()
	f.write(func(q *db.Queries) error { return q.DeleteProject(f.ctx, id) })
}

func (f *fixture) For(serverID int64) (nodeapi.Desired, Problems) {
	f.t.Helper()
	d, problems, err := f.forVault(serverID, f.vault)
	if err != nil {
		f.t.Fatal(err)
	}
	return d, problems
}

func (f *fixture) forVault(serverID int64, v *vault.Vault) (nodeapi.Desired, Problems, error) {
	return For(f.ctx, db.New(f.store.ReadDB()), v, serverID)
}

// config is an app's config with web and jobs roles on host, reading the
// secrets named.
func config(app, host string, secrets ...string) string {
	s := fmt.Sprintf("app: %s\nimage: ghcr.io/acme/%s\nservers:\n  web:\n    hosts: [%s]\n    port: 3000\n    http:\n      hosts: [%s.example.com]\n  jobs:\n    hosts: [%s]\n",
		app, app, host, app, host)
	if len(secrets) > 0 {
		s += "env:\n  secret: [" + strings.Join(secrets, ", ") + "]\n"
	}
	return s
}

func files(app, host string, secrets ...string) map[string]string {
	return map[string]string{"deploy/" + app + ".yml": config(app, host, secrets...)}
}

func keys(units []nodeapi.Unit) []string {
	out := []string{}
	for _, u := range units {
		out = append(out, u.Key)
	}
	return out
}

func TestForOneUnitPerApp(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	fs := files("shop", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: fs, versionPath: "VERSION", roles: []string{"web", "jobs"}, server: s})
	f.release(app, "v1", f.now.Add(-time.Hour))
	f.release(app, "v2", f.now)

	d, problems := f.For(s)
	if len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
	if len(d.Units) != 1 {
		t.Fatalf("units = %+v, want 1", d.Units)
	}
	u := d.Units[0]
	want := nodeapi.Unit{
		Key: "shop", Project: p, Host: "web-1", ConfigPath: "deploy/shop.yml", Files: fs,
		Version: "v2", Secrets: map[string]string{},
	}
	want.Fingerprint = nodeapi.Fingerprint(want)
	if !reflect.DeepEqual(u, want) {
		t.Errorf("unit = %+v\nwant   %+v", u, want)
	}
	if d.Revision != nodeapi.Revision(d) {
		t.Errorf("revision = %q, want %q", d.Revision, nodeapi.Revision(d))
	}
	if d.Remove == nil || len(d.Remove) != 0 {
		t.Errorf("remove = %#v, want empty", d.Remove)
	}
}

func TestForDestinationKeyAndOverlay(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	fs := files("shop", "web-1")
	fs["deploy/shop.production.yml"] = "env:\n  clear: { RAILS_ENV: production }\n"
	f.app(appSpec{project: p, service: "shop", destination: "production", files: fs, roles: []string{"web"}, server: s})

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	u := d.Units[0]
	if u.Key != "shop-production" || u.Destination != "production" || !reflect.DeepEqual(u.Files, fs) {
		t.Errorf("unit = %+v", u)
	}
}

func TestForUnitsSortedByKey(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.app(appSpec{project: p, service: "zeta", files: files("zeta", "web-1"), roles: []string{"web"}, server: s})
	f.app(appSpec{project: p, service: "alpha", files: files("alpha", "web-1"), roles: []string{"web"}, server: s})

	d, _ := f.For(s)
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"alpha", "zeta"}) {
		t.Errorf("keys = %v", got)
	}
}

func TestForOnlyNodesProjects(t *testing.T) {
	f := newFixture(t)
	nodes := f.project("infra", "nodes")
	ci := f.project("legacy", "ci")
	s := f.server("web-1", "web-1")
	f.app(appSpec{project: nodes, service: "shop", files: files("shop", "web-1"), roles: []string{"web"}, server: s})
	f.app(appSpec{project: ci, service: "blog", files: files("blog", "web-1"), roles: []string{"web"}, server: s})

	d, _ := f.For(s)
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"shop"}) {
		t.Errorf("keys = %v, want [shop]", got)
	}
}

func TestForOtherServersAppsAbsent(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s1 := f.server("web-1", "web-1")
	s2 := f.server("web-2", "web-2")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1"), roles: []string{"web"}, server: s1})
	f.app(appSpec{project: p, service: "blog", files: files("blog", "web-2"), roles: []string{"web"}, server: s2})

	d, _ := f.For(s1)
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"shop"}) {
		t.Errorf("keys = %v, want [shop]", got)
	}
}

func TestForSecretsDecrypted(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1", "SECRET_KEY_BASE"), roles: []string{"web"}, server: s})
	f.secret(p, "SECRET_KEY_BASE", "s3cret")
	f.secret(p, "UNUSED", "nope")

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	if got := d.Units[0].Secrets; !reflect.DeepEqual(got, map[string]string{"SECRET_KEY_BASE": "s3cret"}) {
		t.Errorf("secrets = %v", got)
	}
}

func TestForSecretNamesAsSyncStoresThem(t *testing.T) {
	// Sync stores names upper-cased; the node looks a value up under the
	// name its config writes.
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1", "secret_key_base"), roles: []string{"web"}, server: s})
	f.secret(p, "SECRET_KEY_BASE", "s3cret")

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	if got := d.Units[0].Secrets; !reflect.DeepEqual(got, map[string]string{"secret_key_base": "s3cret"}) {
		t.Errorf("secrets = %v", got)
	}

	// A name sync never stores, such as GitHub's own, is missing as the
	// Secrets page would name it.
	f.write(func(q *db.Queries) error {
		return q.SetAppConfigFiles(f.ctx, db.SetAppConfigFilesParams{ConfigFiles: store.StringMap(files("shop", "web-1", "secret_key_base", "github_token")), UpdatedAt: f.ts(), ID: app})
	})
	_, problems = f.For(s)
	if len(problems) != 1 || !reflect.DeepEqual(problems[0].MissingSecrets, []string{"GITHUB_TOKEN"}) {
		t.Errorf("problems = %+v, want GITHUB_TOKEN missing", problems)
	}
}

func TestForMissingSecretLeavesUnitOut(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1", "SECRET_KEY_BASE", "API_TOKEN"), roles: []string{"web"}, server: s})
	f.app(appSpec{project: p, service: "blog", files: files("blog", "web-1"), roles: []string{"web"}, server: s})
	f.secret(p, "SECRET_KEY_BASE", "s3cret")

	d, problems := f.For(s)
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"blog"}) {
		t.Errorf("keys = %v, want [blog]", got)
	}
	want := Problems{{AppID: app, Project: p, Key: "shop", MissingSecrets: []string{"API_TOKEN"}}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

func TestForNilVault(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1", "SECRET_KEY_BASE"), roles: []string{"web"}, server: s})
	f.app(appSpec{project: p, service: "blog", files: files("blog", "web-1"), roles: []string{"web"}, server: s})
	f.secret(p, "SECRET_KEY_BASE", "s3cret")

	d, problems, err := f.forVault(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"blog"}) {
		t.Errorf("keys = %v, want [blog]", got)
	}
	want := Problems{{AppID: app, Project: p, Key: "shop", MissingSecrets: []string{"SECRET_KEY_BASE"}}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

func TestForHostIsServersNameElseHostname(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	// Git names this server by its hostname; the name is something else.
	s := f.server("web-1", "web-1.internal")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1.internal"), roles: []string{"web"}, server: s})
	// This config names the server by its name.
	f.app(appSpec{project: p, service: "blog", files: files("blog", "web-1"), roles: []string{"web"}, server: s})

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 2 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	hosts := map[string]string{}
	for _, u := range d.Units {
		hosts[u.Key] = u.Host
	}
	if want := map[string]string{"blog": "web-1", "shop": "web-1.internal"}; !reflect.DeepEqual(hosts, want) {
		t.Errorf("hosts = %v, want %v", hosts, want)
	}
}

func TestForNoMatchingHostLeavesUnitOut(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	// The assignment is stale: the config now lists another host.
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-9"), roles: []string{"web"}, server: s})

	d, problems := f.For(s)
	if len(d.Units) != 0 {
		t.Errorf("units = %+v, want none", d.Units)
	}
	if len(problems) != 1 || problems[0].AppID != app || !problems[0].NoMatchingHost {
		t.Errorf("problems = %+v", problems)
	}
}

func TestForVersionEmptyWithoutVersionFile(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1"), roles: []string{"web"}, server: s})
	f.release(app, "abc1234", f.now) // named by commit: not an image tag

	d, _ := f.For(s)
	if len(d.Units) != 1 || d.Units[0].Version != "" {
		t.Errorf("units = %+v, want one with no version", d.Units)
	}
}

func TestForVersionEmptyWithoutRelease(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1"), versionPath: "VERSION", roles: []string{"web"}, server: s})

	d, _ := f.For(s)
	if len(d.Units) != 1 || d.Units[0].Version != "" {
		t.Errorf("units = %+v, want one with no version", d.Units)
	}
}

func TestForBadConfigLeavesOnlyThatUnitOut(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	bad := f.app(appSpec{project: p, service: "shop", files: map[string]string{"deploy/shop.yml": "app: [\n"}, roles: []string{"web"}, server: s})
	f.app(appSpec{project: p, service: "blog", files: files("blog", "web-1"), roles: []string{"web"}, server: s})
	// No text at all: an app synced before config text was kept.
	empty := f.app(appSpec{project: p, service: "wiki", files: nil, roles: []string{"web"}, server: s})
	// Broken and not assigned here: nothing says it is this server's.
	f.app(appSpec{project: p, service: "elsewhere", files: map[string]string{"deploy/elsewhere.yml": "app: [\n"}})

	d, problems := f.For(s)
	if got := keys(d.Units); !reflect.DeepEqual(got, []string{"blog"}) {
		t.Errorf("keys = %v, want [blog]", got)
	}
	if len(problems) != 2 || problems[0].AppID != bad || problems[0].ConfigError == "" ||
		problems[1].AppID != empty || problems[1].ConfigError == "" {
		t.Errorf("problems = %+v", problems)
	}
}

func TestRemoveListsGoneApp(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1"), roles: []string{"web"}, server: s})
	f.report(s, p, "shop", nodeapi.StatusSucceeded)
	f.report(s, p, "old", nodeapi.StatusSucceeded)
	f.report(s, p, "older", nodeapi.StatusFailed)

	d, _ := f.For(s)
	if !reflect.DeepEqual(d.Remove, []string{"old", "older"}) {
		t.Errorf("remove = %v, want [old older]", d.Remove)
	}
}

func TestRemoveKeepsAppMovedToAnotherServer(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s1 := f.server("web-1", "web-1")
	s2 := f.server("web-2", "web-2")
	f.app(appSpec{project: p, service: "shop", files: files("shop", "web-2"), roles: []string{"web"}, server: s2})
	f.report(s1, p, "shop", nodeapi.StatusSucceeded)

	d, _ := f.For(s1)
	if len(d.Remove) != 0 {
		t.Errorf("remove = %v, want empty: the project still has the app", d.Remove)
	}
}

func TestRemoveSkipsCIProject(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.report(s, p, "old", nodeapi.StatusSucceeded)
	f.setMode(p, "ci")

	d, _ := f.For(s)
	if len(d.Remove) != 0 {
		t.Errorf("remove = %v, want empty", d.Remove)
	}
}

func TestRemoveSkipsDeletedProject(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.report(s, p, "old", nodeapi.StatusSucceeded)
	f.deleteProject(p)

	d, _ := f.For(s)
	if len(d.Remove) != 0 {
		t.Errorf("remove = %v, want empty", d.Remove)
	}
}

func TestRemoveSkipsAlreadyRemoved(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.report(s, p, "old", nodeapi.StatusRemoved)

	d, _ := f.For(s)
	if len(d.Remove) != 0 {
		t.Errorf("remove = %v, want empty", d.Remove)
	}
}

func TestRemoveSkipsKeyAnotherProjectNowServes(t *testing.T) {
	f := newFixture(t)
	a := f.project("a", "nodes")
	b := f.project("b", "nodes")
	s := f.server("web-1", "web-1")
	f.report(s, a, "shop", nodeapi.StatusSucceeded) // a no longer has shop
	f.app(appSpec{project: b, service: "shop", files: files("shop", "web-1"), roles: []string{"web"}, server: s})

	d, _ := f.For(s)
	if len(d.Remove) != 0 || !reflect.DeepEqual(keys(d.Units), []string{"shop"}) {
		t.Errorf("units = %v remove = %v, want [shop] and none", keys(d.Units), d.Remove)
	}
}

func TestRevisionChangesWithVersion(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", "web-1"), versionPath: "VERSION", roles: []string{"web"}, server: s})
	f.release(app, "v1", f.now.Add(-time.Hour))

	before, _ := f.For(s)
	again, _ := f.For(s)
	if before.Revision != again.Revision {
		t.Fatalf("revision moved with nothing changed: %q then %q", before.Revision, again.Revision)
	}
	f.release(app, "v2", f.now)
	after, _ := f.For(s)
	if after.Revision == before.Revision {
		t.Errorf("revision %q did not change with the version", after.Revision)
	}
}

func TestForUnknownServerFails(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.forVault(99, f.vault); err == nil {
		t.Error("For(unknown server) = nil error")
	}
}

// splitYAML is shop with web on web-1 (reading WEB_S), jobs on web-2 (reading
// JOBS_S), a db accessory from Docker Hub on db-1 (DB_S) and a cache
// accessory from the app's registry on cache-1 (CACHE_S).
const splitYAML = `app: shop
image: ghcr.io/acme/shop
servers:
  web:
    hosts: [web-1]
    port: 3000
    http:
      hosts: [shop.example.com]
    env:
      secret: [WEB_S]
  jobs:
    hosts: [web-2]
    env:
      secret: [JOBS_S]
env:
  secret: [APP_S]
registry:
  server: ghcr.io
  username: acme
  password: REG
accessories:
  db:
    image: postgres:17
    hosts: [db-1.internal]
    env: { secret: [DB_S] }
  cache:
    image: ghcr.io/acme/cache:1
    hosts: [cache-1]
    env: { secret: [CACHE_S] }
`

func (f *fixture) splitApp(p int64, roles []string, server int64) int64 {
	f.t.Helper()
	app := f.app(appSpec{project: p, service: "shop", files: map[string]string{"deploy/shop.yml": splitYAML},
		versionPath: "VERSION", roles: roles, server: server})
	f.release(app, "v3", f.now)
	return app
}

func TestForSecretsOnlyWhatTheHostNeeds(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	web1 := f.server("web-1", "web-1")
	f.splitApp(p, []string{"web"}, web1)
	// JOBS_S, DB_S and CACHE_S are unset: none is read on web-1.
	for _, n := range []string{"APP_S", "WEB_S", "REG"} {
		f.secret(p, n, "v-"+n)
	}

	d, problems := f.For(web1)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	u := d.Units[0]
	want := map[string]string{"APP_S": "v-APP_S", "WEB_S": "v-WEB_S", "REG": "v-REG"}
	if !reflect.DeepEqual(u.Secrets, want) || u.Version != "v3" || u.Host != "web-1" {
		t.Errorf("unit = %+v", u)
	}
}

func TestForMissingSecretOfThisHostOnly(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	web2 := f.server("web-2", "web-2")
	app := f.splitApp(p, []string{"jobs"}, web2)
	f.secret(p, "APP_S", "a")

	d, problems := f.For(web2)
	if len(d.Units) != 0 {
		t.Errorf("units = %+v, want none", d.Units)
	}
	want := Problems{{AppID: app, Project: p, Key: "shop", MissingSecrets: []string{"JOBS_S", "REG"}}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

func TestForAccessoryOnlyHostGetsUnit(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	web1 := f.server("web-1", "web-1")
	db1 := f.server("db-1", "db-1.internal") // Git names it by hostname
	f.splitApp(p, []string{"web"}, web1)
	f.secret(p, "DB_S", "pg")

	d, problems := f.For(db1)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	u := d.Units[0]
	// No role here: accessories only, whatever the releases. Postgres comes
	// from Docker Hub, so no registry login.
	if u.Key != "shop" || u.Host != "db-1.internal" || u.Version != "" ||
		!reflect.DeepEqual(u.Secrets, map[string]string{"DB_S": "pg"}) {
		t.Errorf("unit = %+v", u)
	}
	if u.Fingerprint != nodeapi.Fingerprint(u) {
		t.Error("fingerprint not set")
	}
}

func TestForAccessoryFromAppRegistryNeedsLogin(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	web1 := f.server("web-1", "web-1")
	cache1 := f.server("cache-1", "cache-1")
	app := f.splitApp(p, []string{"web"}, web1)
	f.secret(p, "CACHE_S", "c")

	d, problems := f.For(cache1)
	if len(d.Units) != 0 {
		t.Errorf("units = %+v, want none", d.Units)
	}
	want := Problems{{AppID: app, Project: p, Key: "shop", MissingSecrets: []string{"REG"}}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
	f.secret(p, "REG", "r")
	if d, _ = f.For(cache1); len(d.Units) != 1 || d.Units[0].Secrets["REG"] != "r" {
		t.Errorf("units = %+v", d.Units)
	}
}

func TestForRoleAndAccessoryOnOneHostIsOneUnit(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	src := config("shop", "web-1", "APP_S") + "accessories:\n  db:\n    image: postgres:17\n    hosts: [web-1]\n    env: { secret: [DB_S] }\n"
	app := f.app(appSpec{project: p, service: "shop", files: map[string]string{"deploy/shop.yml": src},
		versionPath: "VERSION", roles: []string{"web", "jobs"}, server: s})
	f.release(app, "v1", f.now)
	f.secret(p, "APP_S", "a")
	f.secret(p, "DB_S", "d")

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	u := d.Units[0]
	if u.Version != "v1" || u.Host != "web-1" || !reflect.DeepEqual(u.Secrets, map[string]string{"APP_S": "a", "DB_S": "d"}) {
		t.Errorf("unit = %+v", u)
	}
}

func TestForAccessoriesOnlyApp(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("db-1", "db-1")
	src := "app: pg\naccessories:\n  db:\n    image: postgres:17\n    hosts: [db-1]\n"
	f.app(appSpec{project: p, service: "pg", files: map[string]string{"deploy/pg.yml": src}})
	ci := f.project("legacy", "ci")
	f.app(appSpec{project: ci, service: "redis", files: map[string]string{"deploy/redis.yml": strings.ReplaceAll(src, "pg", "redis")}})

	d, problems := f.For(s)
	if len(problems) != 0 || !reflect.DeepEqual(keys(d.Units), []string{"pg"}) {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	if u := d.Units[0]; u.Host != "db-1" || u.Version != "" || len(u.Secrets) != 0 {
		t.Errorf("unit = %+v", u)
	}
}

func TestForKeyConflictAcrossProjects(t *testing.T) {
	f := newFixture(t)
	// Project "b" sorts first by name, so query order is not app id order.
	pa := f.project("zz", "nodes")
	pb := f.project("aa", "nodes")
	s := f.server("web-1", "web-1")
	first := f.app(appSpec{project: pa, service: "web", files: files("web", "web-1"), roles: []string{"web"}, server: s})
	second := f.app(appSpec{project: pb, service: "web", files: files("web", "web-1"), roles: []string{"web"}, server: s})
	// b once ran web here under its own project id; the clash must not
	// turn that report into a removal.
	f.report(s, pb, "web", nodeapi.StatusSucceeded)

	var revisions []string
	for range 3 {
		d, problems := f.For(s)
		if len(d.Units) != 1 || d.Units[0].Project != pa {
			t.Fatalf("units = %+v, want only project %d's web", d.Units, pa)
		}
		want := Problems{{AppID: second, Project: pb, Key: "web", ConflictsWith: first}}
		if !reflect.DeepEqual(problems, want) {
			t.Fatalf("problems = %+v\nwant       %+v", problems, want)
		}
		if len(d.Remove) != 0 {
			t.Errorf("remove = %v, want none", d.Remove)
		}
		revisions = append(revisions, d.Revision)
	}
	if revisions[0] != revisions[1] || revisions[1] != revisions[2] {
		t.Errorf("revisions moved: %v", revisions)
	}
}

func TestForKeyConflictInOneProject(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	first := f.app(appSpec{project: p, service: "web", configPath: "deploy/web.yml",
		files: map[string]string{"deploy/web.yml": config("web", "web-1")}, roles: []string{"web"}, server: s})
	second := f.app(appSpec{project: p, service: "web", configPath: "other/web.yml",
		files: map[string]string{"other/web.yml": config("web", "web-1")}, roles: []string{"web"}, server: s})

	d, problems := f.For(s)
	if len(d.Units) != 1 || d.Units[0].ConfigPath != "deploy/web.yml" {
		t.Fatalf("units = %+v, want deploy/web.yml's", d.Units)
	}
	want := Problems{{AppID: second, Project: p, Key: "web", ConflictsWith: first}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

func TestForKeyHeldByLowerAppWithProblem(t *testing.T) {
	f := newFixture(t)
	pa := f.project("a", "nodes")
	pb := f.project("b", "nodes")
	s := f.server("web-1", "web-1")
	first := f.app(appSpec{project: pa, service: "web", files: files("web", "web-1", "MISSING"), roles: []string{"web"}, server: s})
	second := f.app(appSpec{project: pb, service: "web", files: files("web", "web-1"), roles: []string{"web"}, server: s})

	// The key stays the lower app's while it cannot run, so the higher app
	// does not take it over until the secret is set.
	d, problems := f.For(s)
	if len(d.Units) != 0 {
		t.Errorf("units = %+v, want none", d.Units)
	}
	want := Problems{
		{AppID: first, Project: pa, Key: "web", MissingSecrets: []string{"MISSING"}},
		{AppID: second, Project: pb, Key: "web", ConflictsWith: first},
	}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

func TestForKeyTooLong(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	long := strings.Repeat("a", nodeapi.MaxKeyBytes+1)
	id := f.app(appSpec{project: p, service: long, files: files(long, "web-1"), roles: []string{"web"}, server: s})

	d, problems := f.For(s)
	if len(d.Units) != 0 {
		t.Fatalf("units = %+v, want none: a node can't report a key that long", d.Units)
	}
	want := Problems{{AppID: id, Project: p, Key: long, KeyTooLong: true}}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("problems = %+v\nwant       %+v", problems, want)
	}
}

// setRole gives the server a role, as an operator does.
func (f *fixture) setRole(serverID int64, role string) {
	f.t.Helper()
	f.write(func(q *db.Queries) error {
		return q.SetServerRole(f.ctx, db.SetServerRoleParams{Role: role, UpdatedAt: f.ts(), ID: serverID})
	})
}

func TestDesiredStarRoleUnit(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	node := f.server("node-1", "node-1.internal")
	f.setRole(node, "node")
	plain := f.server("plain-1", "plain-1")
	fs := files("shop", `"*"`)
	app := f.app(appSpec{project: p, service: "shop", files: fs, versionPath: "VERSION", roles: []string{"web", "jobs"}, server: node})
	f.release(app, "v1", f.now)

	d, problems := f.For(node)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	if u := d.Units[0]; u.Host != "node-1" || u.Version != "v1" || u.Connector {
		t.Errorf("unit = %+v", u)
	}

	// Assigned to a server that is no node: "*" does not name it.
	f.write(func(q *db.Queries) error {
		return q.CreateAssignment(f.ctx, db.CreateAssignmentParams{AppID: app, ServerID: plain, Role: "web", CreatedAt: f.ts(), UpdatedAt: f.ts()})
	})
	d, problems = f.For(plain)
	want := Problems{{AppID: app, Project: p, Key: "shop", NoMatchingHost: true}}
	if len(d.Units) != 0 || !reflect.DeepEqual(problems, want) {
		t.Errorf("units = %+v problems = %+v", d.Units, problems)
	}
}

// tunnelYAML runs cloudflared on every node; web runs on web-1 only.
const tunnelYAML = `app: edge
image: ghcr.io/acme/edge
servers:
  web:
    hosts: [web-1]
accessories:
  cf:
    image: cloudflare/cloudflared:2025.1.0
    hosts: ["*"]
`

func TestDesiredConnectorUnitOnEveryNode(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	n1 := f.server("node-1", "node-1")
	f.setRole(n1, "node")
	n2 := f.server("node-2", "node-2")
	f.setRole(n2, "node")
	web := f.server("web-1", "web-1")
	f.setRole(web, "node")
	plain := f.server("plain-1", "plain-1")
	app := f.app(appSpec{project: p, service: "edge", files: map[string]string{"deploy/edge.yml": tunnelYAML},
		versionPath: "VERSION", roles: []string{"web"}, server: web})
	f.release(app, "v1", f.now)
	tunnel := "app: tunnel\naccessories:\n  cf:\n    image: docker.io/cloudflare/cloudflared:latest\n    hosts: [\"*\"]\n"
	f.app(appSpec{project: p, service: "tunnel", files: map[string]string{"deploy/tunnel.yml": tunnel}})

	for _, s := range []int64{n1, n2} {
		d, problems := f.For(s)
		if len(problems) != 0 || !reflect.DeepEqual(keys(d.Units), []string{"edge", "tunnel"}) {
			t.Fatalf("server %d: units = %+v problems = %+v", s, d.Units, problems)
		}
		for _, u := range d.Units {
			if !u.Connector || u.Version != "" || u.Host != map[int64]string{n1: "node-1", n2: "node-2"}[s] {
				t.Errorf("server %d: unit = %+v", s, u)
			}
			if u.Fingerprint != nodeapi.Fingerprint(u) {
				t.Errorf("server %d: fingerprint not set", s)
			}
		}
	}

	// On web-1 edge runs its web role too, so it is no connector.
	d, _ := f.For(web)
	for _, u := range d.Units {
		if want := u.Key == "tunnel"; u.Connector != want {
			t.Errorf("web-1: unit %s connector = %v, want %v", u.Key, u.Connector, want)
		}
	}

	if d, problems := f.For(plain); len(d.Units) != 0 || len(problems) != 0 {
		t.Errorf("plain-1: units = %+v problems = %+v", d.Units, problems)
	}
}

func TestDesiredConnectorNeedsOnlyCloudflared(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("db-1", "db-1")
	f.setRole(s, "node")
	src := "app: pg\naccessories:\n  db:\n    image: postgres:17\n    hosts: [db-1]\n  cf:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [\"*\"]\n"
	f.app(appSpec{project: p, service: "pg", files: map[string]string{"deploy/pg.yml": src}})

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 || d.Units[0].Connector {
		t.Errorf("units = %+v problems = %+v", d.Units, problems)
	}
}

func TestDesiredStarRoleSkipsServerThatIsNoNode(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	node := f.server("node-1", "node-1")
	f.setRole(node, "node")
	for _, role := range []string{"", "build"} {
		db1 := f.server("db-"+role, "db-"+role)
		f.setRole(db1, role)
		src := "app: shop" + role + "\nimage: ghcr.io/acme/shop\nservers:\n  web:\n    hosts: [\"*\"]\naccessories:\n  db:\n    image: postgres:17\n    hosts: [db-" + role + "]\n" +
			"  cf:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [\"*\"]\n"
		app := f.app(appSpec{project: p, service: "shop" + role, files: map[string]string{"deploy/shop" + role + ".yml": src},
			versionPath: "VERSION", roles: []string{"web"}, server: node})
		f.release(app, "v1", f.now)

		d, problems := f.For(db1)
		if len(problems) != 0 || len(d.Units) != 1 {
			t.Fatalf("role %q: units = %+v problems = %+v", role, d.Units, problems)
		}
		if u := d.Units[0]; u.Host != "db-"+role || u.Version != "" || u.Connector || u.Node {
			t.Errorf("role %q: unit = %+v, want the accessory only", role, u)
		}
	}
	d, _ := f.For(node)
	for _, u := range d.Units {
		if !u.Node || u.Version != "v1" || u.Host != "node-1" || u.Connector {
			t.Errorf("node: unit = %+v", u)
		}
	}
}

// A node's unit whose config lists no "*" is not marked Node, so it keeps
// the fingerprint it had before nodes had a role.
func TestDesiredNodeFlagOnlyWithStar(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	s := f.server("web-1", "web-1")
	f.setRole(s, "node")
	fs := files("shop", "web-1")
	app := f.app(appSpec{project: p, service: "shop", files: fs, versionPath: "VERSION", roles: []string{"web", "jobs"}, server: s})
	f.release(app, "v2", f.now)

	d, problems := f.For(s)
	if len(problems) != 0 || len(d.Units) != 1 {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	want := nodeapi.Unit{
		Key: "shop", Project: p, Host: "web-1", ConfigPath: "deploy/shop.yml", Files: fs,
		Version: "v2", Secrets: map[string]string{},
	}
	want.Fingerprint = nodeapi.Fingerprint(want)
	if u := d.Units[0]; u.Node || u.Fingerprint != want.Fingerprint {
		t.Errorf("unit = %+v\nwant fingerprint %s, Node false", u, want.Fingerprint)
	}
}

// A server just given role node has no assignments until the sync that
// follows writes them. Its desired state must never be a connector alone,
// which would route the tunnel's traffic to a node with no apps: the apps
// listing "*" are its units already, beside the connector.
func TestDesiredNewNodeGetsStarAppsWithConnector(t *testing.T) {
	f := newFixture(t)
	p := f.project("infra", "nodes")
	old := f.server("node-1", "node-1")
	f.setRole(old, "node")
	app := f.app(appSpec{project: p, service: "shop", files: files("shop", `"*"`), versionPath: "VERSION", roles: []string{"web", "jobs"}, server: old})
	f.release(app, "v1", f.now)
	tunnel := "app: tunnel\naccessories:\n  cf:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [\"*\"]\n"
	f.app(appSpec{project: p, service: "tunnel", files: map[string]string{"deploy/tunnel.yml": tunnel}})

	fresh := f.server("node-2", "node-2")
	f.setRole(fresh, "node") // no assignment on node-2 yet

	d, problems := f.For(fresh)
	if len(problems) != 0 || !reflect.DeepEqual(keys(d.Units), []string{"shop", "tunnel"}) {
		t.Fatalf("units = %+v problems = %+v", d.Units, problems)
	}
	for _, u := range d.Units {
		switch u.Key {
		case "shop":
			if u.Connector || !u.Node || u.Version != "v1" || u.Host != "node-2" {
				t.Errorf("shop = %+v", u)
			}
		case "tunnel":
			if !u.Connector || u.Host != "node-2" {
				t.Errorf("tunnel = %+v", u)
			}
		}
	}

	// A server that is no node gets neither.
	plain := f.server("plain-1", "plain-1")
	if d, problems := f.For(plain); len(d.Units) != 0 || len(problems) != 0 {
		t.Errorf("plain-1: units = %+v problems = %+v", d.Units, problems)
	}
}
