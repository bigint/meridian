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
