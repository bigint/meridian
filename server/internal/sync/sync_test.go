package sync

import (
	"cmp"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"maps"
	"slices"
	"strings"
	gosync "sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/appconfigs/appconfigstest"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/githost/githubtest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

const versionFile = "deploy/web.production.version"

func sha(c string) string { return strings.Repeat(c, 40) }

func TestSyncRecordsWhatGitDescribes(t *testing.T) {
	w := newWorld(t)
	if !w.sync(false) {
		t.Fatal("Sync = false, want true")
	}

	var names []string
	for _, a := range w.apps() {
		names = append(names, words.AppName(a.Service, a.Destination))
	}
	if want := []string{"api", "blog", "web · production", "web · staging"}; !slices.Equal(names, want) {
		t.Errorf("apps = %q, want %q", names, want)
	}

	web := w.app("web", "production")
	if !slices.Equal(web.Hostnames, store.Strings{"shop.example.com"}) {
		t.Errorf("hostnames = %q", web.Hostnames)
	}
	servers := w.strings(`SELECT DISTINCT servers.name FROM assignments JOIN servers ON servers.id = assignments.server_id WHERE app_id = ? ORDER BY servers.name`, web.ID)
	if want := []string{"jobs-1.example.com", "web-1.example.com", "web-2.example.com"}; !slices.Equal(servers, want) {
		t.Errorf("servers = %q, want %q", servers, want)
	}
	roles := w.strings(`SELECT role FROM assignments WHERE app_id = ? ORDER BY role`, web.ID)
	if want := []string{"job", "web", "web"}; !slices.Equal(roles, want) {
		t.Errorf("roles = %q, want %q", roles, want)
	}
	if n := w.count(`SELECT count(*) FROM servers WHERE name = 'web-1.example.com'`); n != 1 {
		t.Errorf("%d servers named web-1.example.com, want 1: a server shared by apps appears once", n)
	}
	if n := w.count(`SELECT count(*) FROM servers WHERE name = 'db-1.example.com'`); n != 0 {
		t.Errorf("%d servers named db-1.example.com, want none: an accessory's host is no assignment", n)
	}

	api := w.app("api", "")
	if want := (store.Strings{"API_TOKEN_PRODUCTION", "DATABASE_URL", "REGISTRY_PASSWORD"}); !slices.Equal(api.SecretNames, want) {
		t.Errorf("api secret names = %q, want %q", api.SecretNames, want)
	}
	if len(api.Accessories) != 1 || api.Accessories[0].Image != "postgres:17" ||
		!slices.Equal(api.Accessories[0].Hosts, []string{"db-1.example.com"}) || len(api.Accessories[0].Secrets) != 0 {
		t.Errorf("api accessories = %+v", api.Accessories)
	}
	if got := w.project().LastSyncedSha; got.String != headA {
		t.Errorf("last_synced_sha = %+v, want %s", got, headA)
	}
	if lengths := w.strings(`SELECT DISTINCT length(created_at) FROM apps`); !slices.Equal(lengths, []string{"26"}) {
		t.Errorf("created_at lengths = %q, want 26 characters, as v0.1 wrote", lengths)
	}
}

func TestSecretNames(t *testing.T) {
	w := newWorld(t)
	w.sync(false)

	appsOf := func(name string) []string {
		t.Helper()
		var apps store.Strings
		err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT apps FROM secret_names WHERE project_id = ? AND name = ?`, w.projectID, name).Scan(&apps)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return apps
	}
	names := w.strings(`SELECT name FROM secret_names ORDER BY name`)
	if want := []string{"API_TOKEN_PRODUCTION", "DATABASE_URL", "RAILS_MASTER_KEY", "REGISTRY_PASSWORD"}; !slices.Equal(names, want) {
		t.Errorf("secret names = %q, want %q", names, want)
	}
	if got, want := appsOf("REGISTRY_PASSWORD"), []string{"api", "blog", "web · production", "web · staging"}; !slices.Equal(got, want) {
		t.Errorf("REGISTRY_PASSWORD apps = %q, want %q", got, want)
	}

	replica := `app: replica
image: example/replica
servers:
  web:
    hosts: [web-1.example.com]
env:
  secret: [DATABASE_URL, SINGAPORE_REPLICA_URL]
registry: { server: ghcr.io, username: example, password: REGISTRY_PASSWORD }
`
	ghcr := `app: ghcr
image: example/ghcr
servers:
  web:
    hosts: [web-9.example.com]
env: { secret: [GITHUB_TOKEN, SMTP_PASSWORD, smtp_user] }
registry: { server: ghcr.io, username: example, password: REGISTRY_PASSWORD }
`
	w.setRepo(map[string]*string{"deploy/replica.yml": &replica, "deploy/ghcr.yml": &ghcr}, sha("f"), nil)
	if !w.sync(false) {
		t.Fatal("a config with a name GitHub can't store stopped the sync")
	}
	if got, want := w.app("replica", "").SecretNames, (store.Strings{"DATABASE_URL", "REGISTRY_PASSWORD", "SINGAPORE_REPLICA_URL"}); !slices.Equal(got, want) {
		t.Errorf("replica secret names = %q, want %q", got, want)
	}
	if got := appsOf("SINGAPORE_REPLICA_URL"); !slices.Equal(got, []string{"replica"}) {
		t.Errorf("SINGAPORE_REPLICA_URL apps = %q", got)
	}
	if !w.hasApp("ghcr") {
		t.Error("no ghcr app")
	}
	if got := appsOf("SMTP_PASSWORD"); !slices.Equal(got, []string{"ghcr"}) {
		t.Errorf("SMTP_PASSWORD apps = %q, want [ghcr]", got)
	}
	if got := appsOf("SMTP_USER"); !slices.Equal(got, []string{"ghcr"}) {
		t.Errorf("SMTP_USER apps = %q, want [ghcr]: names are upper-cased", got)
	}
	if n := w.count(`SELECT count(*) FROM secret_names WHERE name LIKE 'GITHUB%'`); n != 0 {
		t.Errorf("%d GITHUB_ names recorded, want none", n)
	}

	// The last references go: a name never set goes with them, one that was
	// set stays, referenced by nothing.
	w.exec(`UPDATE secret_names SET last_set_at = '2026-11-30 10:00:00.000000' WHERE name = 'SMTP_PASSWORD'`)
	w.setRepo(nil, sha("e"), nil)
	w.clock.Advance(time.Minute)
	w.sync(false)
	if n := w.count(`SELECT count(*) FROM secret_names WHERE name IN ('SINGAPORE_REPLICA_URL', 'SMTP_USER')`); n != 0 {
		t.Errorf("%d names never set are still recorded with nothing using them", n)
	}
	if got := appsOf("SMTP_PASSWORD"); got == nil || len(got) != 0 {
		t.Errorf("SMTP_PASSWORD apps = %#v, want [] and the row kept", got)
	}

	// One already referenced by nothing is left alone.
	updated := w.strings(`SELECT updated_at FROM secret_names WHERE name = 'SMTP_PASSWORD'`)
	w.clock.Advance(time.Minute)
	w.sync(true)
	if got := w.strings(`SELECT updated_at FROM secret_names WHERE name = 'SMTP_PASSWORD'`); !slices.Equal(got, updated) {
		t.Errorf("updated_at moved from %q to %q", updated, got)
	}
}

func TestMeridianLabels(t *testing.T) {
	w := newWorld(t)
	config := `app: shop
image: example/shop
servers:
  web:
    hosts: [web-9.example.com]
labels: { meridian.kind: node, meridian.source: acme/shop }
registry: { server: ghcr.io, username: example, password: REGISTRY_PASSWORD }
`
	check := func(head, config, kind string, source sql.NullString) {
		t.Helper()
		w.setFiles(map[string]string{"deploy/shop.yml": config}, head, nil)
		w.sync(false)
		shop := w.app("shop", "")
		if shop.Kind != kind || shop.SourceRepo != source {
			t.Errorf("kind, source = %q, %+v; want %q, %+v", shop.Kind, shop.SourceRepo, kind, source)
		}
	}
	check(sha("4"), config, "node", sql.NullString{String: "acme/shop", Valid: true})
	// Git is the record: a label taken out of the config clears it.
	check(sha("3"), strings.Replace(config, "labels: { meridian.kind: node, meridian.source: acme/shop }\n", "", 1), "other", sql.NullString{})
	check(sha("2"), strings.Replace(config, "meridian.kind: node, meridian.source: acme/shop", "meridian.kind: weird", 1), "other", sql.NullString{})
	check(sha("5"), strings.Replace(config, "meridian.kind: node, meridian.source: acme/shop", "meridian.kind: image", 1), "image", sql.NullString{})
	check(sha("1"), strings.Replace(config, "meridian.kind: node, meridian.source: acme/shop", `meridian.kind: accessories, meridian.source: " "`, 1), "accessories", sql.NullString{})
}

// A config with no roles and an accessory only runs accessories, label or
// not: it stays off the board and gets no Deploy button.
func TestAccessoriesOnlyConfigIsAccessories(t *testing.T) {
	w := newWorld(t)
	config := `app: db
image: example/unused
accessories:
  db:
    image: postgres:17
    hosts: [db-1.example.com]
`
	w.setFiles(map[string]string{"deploy/db.yml": config}, sha("1"), nil)
	w.sync(false)
	if errs := w.project().ConfigErrors; len(errs) != 0 {
		t.Fatalf("config errors = %+v", errs)
	}
	if got := w.app("db", "").Kind; got != "accessories" {
		t.Errorf("kind = %q, want accessories", got)
	}
	// With a role it is an app again.
	w.setFiles(map[string]string{"deploy/db.yml": config + "servers:\n  web:\n    hosts: [web-1.example.com]\n"}, sha("2"), nil)
	w.sync(false)
	if got := w.app("db", "").Kind; got != "other" {
		t.Errorf("kind with a role = %q, want other", got)
	}
}

func TestParseErrorsCarryFileAndLine(t *testing.T) {
	w := newWorld(t)
	w.sync(false)

	errs := w.project().ConfigErrors
	if len(errs) != 1 {
		t.Fatalf("config errors = %+v, want one", errs)
	}
	e := errs[0]
	if e.File == nil || *e.File != "deploy/broken.yml" || e.Line == nil || *e.Line != 6 ||
		!strings.Contains(e.Message, "cannot unmarshal") || e.Class != appconfigs.ErrorClass {
		t.Errorf("config error = %+v (file %v, line %v)", e, e.File, e.Line)
	}

	// A .yaml file beside a .yml config is read as a config of its own.
	w.exec(`UPDATE projects SET config_globs = '["deploy/*"]' WHERE id = ?`, w.projectID)
	w.setRepo(map[string]*string{"deploy/web.staging.yml": nil, "deploy/web.staging.yaml": ptr(w.fixture["deploy/web.staging.yml"])}, sha("1"), nil)
	w.sync(false)
	var files []string
	for _, e := range w.project().ConfigErrors {
		if e.File != nil {
			files = append(files, *e.File)
		}
	}
	if !slices.Contains(files, "deploy/web.staging.yaml") {
		t.Errorf("config errors name %q, want deploy/web.staging.yaml among them", files)
	}
}

func TestAConfigThatStopsParsingKeepsItsApp(t *testing.T) {
	w := newWorld(t)
	history := map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}}}
	w.setRepo(nil, headA, history)
	w.sync(false)
	web := w.app("web", "production")
	w.exec(`INSERT INTO deploys (app_id, version, commit_sha, created_at, updated_at) VALUES (?, 'v42', ?, '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, web.ID, sha("c"))

	w.setRepo(map[string]*string{"deploy/web.production.yml": ptr("servers:\n  web:\n    hosts: web-1.example.com\n")}, sha("d"), history)
	w.sync(false)

	var files []string
	for _, e := range w.project().ConfigErrors {
		if e.File != nil {
			files = append(files, *e.File)
		}
	}
	if !slices.Contains(files, "deploy/web.production.yml") {
		t.Errorf("config errors name %q, want deploy/web.production.yml among them", files)
	}
	deploys := w.count(`SELECT count(*) FROM deploys WHERE app_id = ?`, web.ID)
	releases := w.count(`SELECT count(*) FROM releases WHERE app_id = ?`, web.ID)
	if deploys != 1 || releases != 2 {
		t.Errorf("deploys, releases = %d, %d; want 1, 2", deploys, releases)
	}
	servers := w.strings(`SELECT DISTINCT servers.name FROM assignments JOIN servers ON servers.id = assignments.server_id WHERE app_id = ? ORDER BY servers.name`, web.ID)
	if want := []string{"jobs-1.example.com", "web-1.example.com", "web-2.example.com"}; !slices.Equal(servers, want) {
		t.Errorf("servers = %q, want %q", servers, want)
	}
}

// A config turned back into Kamal YAML no longer parses: it is that config's
// error, and its app, releases and deploys stay until it parses again.
func TestSyncKamalConfigKeepsApps(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE projects SET config_globs = '["config/*.yml"]' WHERE id = ?`, w.projectID)
	history := map[string][]githubtest.Commit{
		"config/shop.version": {{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}},
	}
	w.setFiles(map[string]string{
		"config/shop.yml":     appconfigstest.Good("shop"),
		"config/shop.version": "v42\n",
	}, headA, history)
	if !w.sync(false) {
		t.Fatal("Sync = false")
	}
	shop := w.app("shop", "")
	w.exec(`INSERT INTO deploys (app_id, version, commit_sha, created_at, updated_at) VALUES (?, 'v42', ?, '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, shop.ID, sha("c"))
	if errs := w.project().ConfigErrors; len(errs) != 0 {
		t.Fatalf("config errors = %+v, want none", errs)
	}

	kamal := "service: shop\nimage: example/shop\nservers:\n  - web-9.example.com\n"
	w.setFiles(map[string]string{
		"config/shop.yml":     kamal,
		"config/shop.version": "v42\n",
	}, sha("d"), history)
	w.sync(false)

	errs := w.project().ConfigErrors
	if len(errs) != 1 {
		t.Fatalf("config errors = %+v, want one", errs)
	}
	e := errs[0]
	if e.Class != appconfigs.ErrorClass || e.File == nil || *e.File != "config/shop.yml" || e.Line == nil || *e.Line != 1 {
		t.Errorf("config error = %+v (file %v, line %v)", e, e.File, e.Line)
	}
	if !w.hasApp("shop") {
		t.Fatal("the app was removed")
	}
	deploys := w.count(`SELECT count(*) FROM deploys WHERE app_id = ?`, shop.ID)
	releases := w.count(`SELECT count(*) FROM releases WHERE app_id = ?`, shop.ID)
	if deploys != 1 || releases != 2 {
		t.Errorf("deploys, releases = %d, %d; want 1, 2", deploys, releases)
	}
}

// A YAML file that matches the glob but is no app's config is that file's
// error, beside the apps that parsed.
func TestSyncStrayYAMLIsConfigError(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE projects SET config_globs = '["config/*.yml"]' WHERE id = ?`, w.projectID)
	w.setFiles(map[string]string{
		"config/shop.yml":  appconfigstest.Good("shop"),
		"config/notes.yml": "a: 1\n",
	}, headA, nil)
	if !w.sync(false) {
		t.Fatal("Sync = false")
	}

	if apps := w.apps(); len(apps) != 1 || apps[0].Service != "shop" {
		t.Errorf("apps = %+v, want only shop", apps)
	}
	errs := w.project().ConfigErrors
	if len(errs) != 1 || errs[0].File == nil || *errs[0].File != "config/notes.yml" {
		t.Errorf("config errors = %+v, want one for config/notes.yml", errs)
	}
}

func TestAppsGoneFromGitAreRemoved(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	blog := w.app("blog", "")
	var serverID, releaseID int64
	if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT server_id FROM assignments WHERE app_id = ?`, blog.ID).Scan(&serverID); err != nil {
		t.Fatal(err)
	}
	if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT id FROM releases WHERE app_id = ?`, blog.ID).Scan(&releaseID); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO placements (server_id, app_id, container_id, name, observed_at) VALUES (?, ?, 'c1', 'blog-web', '2026-12-01 10:00:00.000000')`, serverID, blog.ID)
	w.exec(`INSERT INTO deploys (app_id, release_id, version, commit_sha, created_at, updated_at) VALUES (?, ?, 'v1', ?, '2026-12-01 10:00:00.000000', '2026-12-01 10:00:00.000000')`, blog.ID, releaseID, sha("c"))

	w.setRepo(map[string]*string{"deploy/blog.yml": nil}, sha("d"), nil)
	w.sync(false)

	if w.hasApp("blog") {
		t.Error("blog is still an app")
	}
	for _, table := range []string{"releases", "assignments", "deploys"} {
		if n := w.count(`SELECT count(*) FROM `+table+` WHERE app_id = ?`, blog.ID); n != 0 {
			t.Errorf("%d %s of blog remain", n, table)
		}
	}
	if n := w.count(`SELECT count(*) FROM placements WHERE container_id = 'c1' AND app_id IS NULL`); n != 1 {
		t.Errorf("the placement's app_id was not cleared")
	}
	if n := w.count(`SELECT count(*) FROM servers WHERE id = ?`, serverID); n != 1 {
		t.Error("blog's server row is gone")
	}
}

func TestNoConfigsMatched(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	w.exec(`UPDATE projects SET config_globs = '["nope/*.yml"]' WHERE id = ?`, w.projectID)
	calls := w.parser.Calls()

	if !w.sync(true) {
		t.Fatal("Sync = false, want true")
	}
	if n := len(w.apps()); n != 0 {
		t.Errorf("%d apps remain, want none", n)
	}
	if got := w.parser.Calls(); got != calls {
		t.Errorf("the parser was called %d times, want none", got-calls)
	}
	if got := w.project().LastSyncedSha.String; got != headA {
		t.Errorf("last_synced_sha = %q", got)
	}
}

func TestReleasesComeFromTheVersionFile(t *testing.T) {
	w := newWorld(t)
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}}})
	w.sync(false)

	web := w.app("web", "production")
	if web.VersionPath.String != versionFile {
		t.Errorf("version_path = %+v", web.VersionPath)
	}
	if got := w.versions(web.ID); !slices.Equal(got, []string{"v42", "v41"}) {
		t.Errorf("versions = %q, want [v42 v41]", got)
	}
	blog := w.app("blog", "")
	if blog.VersionPath.Valid {
		t.Errorf("blog version_path = %q, want NULL", blog.VersionPath.String)
	}
	commits := w.strings(`SELECT commit_sha FROM releases WHERE app_id = ?`, blog.ID)
	if got := w.versions(blog.ID); len(commits) != 1 || !slices.Equal(got, []string{commits[0][:7]}) {
		t.Errorf("blog versions = %q, commits = %q: want one, its short SHA", got, commits)
	}
	messages := w.strings(`SELECT message FROM releases WHERE app_id = ?`, web.ID)
	if !slices.Equal(messages, []string{"Change " + versionFile, "Change " + versionFile}) {
		t.Errorf("messages = %q, want each commit's first line", messages)
	}
}

func TestVersionFilesAreReadInOneGraphQLRequest(t *testing.T) {
	w := newWorld(t)
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {
		{SHA: sha("c"), Content: "v43\n"}, {SHA: sha("b"), Content: "v42\n"}, {SHA: sha("d"), Content: "v41\n"},
	}})
	w.sync(false)

	if got := w.versions(w.app("web", "production").ID); !slices.Equal(got, []string{"v43", "v42", "v41"}) {
		t.Errorf("versions = %q", got)
	}
	if n := w.fake.Count("POST", "/graphql"); n != 1 {
		t.Errorf("%d GraphQL requests, want 1", n)
	}
	if n := w.fake.Count("GET", "/repos/example/infra/contents/"); n != 0 {
		t.Errorf("%d contents requests, want none", n)
	}
}

func TestAMissingOrBlankVersionFileNamesTheReleaseByItsSHA(t *testing.T) {
	w := newWorld(t)
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Missing: true}, {SHA: sha("b"), Content: "\n"}}})
	w.sync(false)

	if got := w.versions(w.app("web", "production").ID); !slices.Equal(got, []string{"ccccccc", "bbbbbbb"}) {
		t.Errorf("versions = %q, want the short SHAs", got)
	}
}

func TestTheNewestReleaseIsTheOneThatLandedLast(t *testing.T) {
	w := newWorld(t)
	now := w.clock.Now()
	// v43 was written on a branch yesterday and rebased onto main after v42.
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {
		{SHA: sha("c"), Content: "v43\n", AuthoredAt: now.Add(-24 * time.Hour), CommittedAt: now.Add(-time.Minute)},
		{SHA: sha("b"), Content: "v42\n", AuthoredAt: now.Add(-time.Hour), CommittedAt: now.Add(-time.Hour)},
	}})
	w.sync(false)
	if got := w.versions(w.app("web", "production").ID); len(got) == 0 || got[0] != "v43" {
		t.Errorf("versions = %q, want v43 newest", got)
	}

	// A rebase-merged pull request lands its commits in the same second, and
	// GitHub lists them newest first.
	w = newWorld(t)
	landed := w.clock.Now().Add(-30 * time.Minute)
	history := []githubtest.Commit{
		{SHA: sha("3"), Content: "v3\n", CommittedAt: landed},
		{SHA: sha("2"), Content: "v2\n", CommittedAt: landed},
		{SHA: sha("1"), Content: "v1\n", CommittedAt: landed.Add(-time.Hour)},
	}
	w.setRepo(map[string]*string{versionFile: ptr("v3\n")}, headA, map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	web := w.app("web", "production")
	if got := w.versions(web.ID); !slices.Equal(got, []string{"v3", "v2", "v1"}) {
		t.Errorf("versions = %q, want [v3 v2 v1]", got)
	}

	// A later sync's release in the same second is newer still.
	history = append([]githubtest.Commit{{SHA: sha("4"), Content: "v4\n", CommittedAt: landed}}, history...)
	w.setRepo(map[string]*string{versionFile: ptr("v4\n")}, sha("e"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	if got := w.versions(web.ID); !slices.Equal(got, []string{"v4", "v3", "v2", "v1"}) {
		t.Errorf("versions = %q, want [v4 v3 v2 v1]", got)
	}
}

func TestOnlyNewCommitsBecomeReleases(t *testing.T) {
	w := newWorld(t)
	history := []githubtest.Commit{{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}}
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	web := w.app("web", "production")

	history = append([]githubtest.Commit{{SHA: sha("d"), Content: "v43\n"}}, history...)
	w.setRepo(map[string]*string{versionFile: ptr("v43\n")}, sha("d"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	if got := w.versions(web.ID); !slices.Equal(got, []string{"v43", "v42", "v41"}) {
		t.Errorf("versions = %q, want one release more", got)
	}

	webCommits, blogCommits := w.commitsFor(versionFile), w.commitsFor("deploy/blog.yml")
	blog := w.fixture["deploy/blog.yml"] + "# changed\n"
	w.setRepo(map[string]*string{versionFile: ptr("v43\n"), "deploy/blog.yml": &blog}, sha("e"), map[string][]githubtest.Commit{versionFile: history})
	w.sync(false)
	if n := w.commitsFor(versionFile) - webCommits; n != 0 {
		t.Errorf("%d commits requests for web · production, whose source SHAs did not change", n)
	}
	if n := w.commitsFor("deploy/blog.yml") - blogCommits; n != 1 {
		t.Errorf("%d commits requests for blog, whose config changed; want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM releases WHERE app_id = ?`, web.ID); n != 3 {
		t.Errorf("web · production has %d releases, want 3", n)
	}
}

func TestAnUnchangedHeadIsNotSyncedAgain(t *testing.T) {
	w := newWorld(t)
	if !w.sync(false) {
		t.Fatal("first Sync = false")
	}
	if w.sync(false) {
		t.Error("second Sync = true, want false")
	}
	var branch *githubtest.Request
	for _, r := range w.fake.Requests() {
		if r.Path == "/repos/example/infra/branches/main" {
			branch = &r
		}
	}
	if branch == nil || branch.Header.Get("If-None-Match") == "" {
		t.Error("the second branch request carried no If-None-Match")
	}
	if !w.sync(true) {
		t.Error("a forced Sync = false")
	}
}

func TestATruncatedTreeStopsTheSync(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	w.fake.SetRepo(repoName, githubtest.Repo{Head: sha("7"), Files: map[string]string{"deploy/blog.yml": w.fixture["deploy/blog.yml"]}, Truncated: true})

	synced, err := w.syncer.Sync(w.ctx, w.projectID, false)
	var gh *githost.Error
	if synced || !errors.As(err, &gh) {
		t.Fatalf("Sync = %v, %v; want false and a *githost.Error", synced, err)
	}
	if n := len(w.apps()); n != 4 {
		t.Errorf("%d apps, want 4", n)
	}
	if got := w.project().LastSyncedSha.String; got != headA {
		t.Errorf("last_synced_sha = %q, want %q", got, headA)
	}
}

func TestAGraphQLErrorStopsTheSync(t *testing.T) {
	w := newWorld(t)
	w.fake.Fail("POST", "/graphql", githubtest.Response{Status: 200, Body: `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`})

	synced, err := w.syncer.Sync(w.ctx, w.projectID, false)
	var gh *githost.Error
	if synced || !errors.As(err, &gh) || gh.Message != "Resource not accessible by integration" {
		t.Fatalf("Sync = %v, %v; want false and GitHub's message", synced, err)
	}
	if p := w.project(); p.LastSyncedSha.Valid {
		t.Errorf("last_synced_sha = %q, want NULL", p.LastSyncedSha.String)
	}
	if n := len(w.apps()); n != 0 {
		t.Errorf("%d apps written", n)
	}
}

// Each request to GitHub waits for a write transaction of its own. Were a
// read made while the sync held the one write connection, it would wait out
// its second and fail.
func TestGitHubIsReadBeforeTheWriteTransaction(t *testing.T) {
	w := newWorld(t)
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}}})
	var (
		mu    gosync.Mutex
		paths []string
		errs  []error
	)
	w.fake.OnRequest = func(r githubtest.Request) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := w.store.WriteTx(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE projects SET name = name WHERE id = ?`, w.projectID)
			return err
		})
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.Method+" "+r.Path)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s %s: %w", r.Method, r.Path, err))
		}
	}
	w.sync(false)

	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 0 {
		t.Errorf("a write transaction waited on a GitHub read: %v", errs)
	}
	for _, want := range []string{"GET /repos/example/infra/branches/main", "GET /repos/example/infra/commits", "POST /graphql"} {
		if !slices.Contains(paths, want) {
			t.Errorf("no %s among the requests %q", want, paths)
		}
	}
}

func TestSyncWritesAllOrNothing(t *testing.T) {
	w := newWorld(t)
	boom := errors.New("boom")
	w.syncer.failBeforeCommit = func() error { return boom }

	if _, err := w.syncer.Sync(w.ctx, w.projectID, false); !errors.Is(err, boom) {
		t.Fatalf("Sync error = %v, want boom", err)
	}
	for _, table := range []string{"apps", "servers", "assignments", "releases", "secret_names"} {
		if n := w.count(`SELECT count(*) FROM ` + table); n != 0 {
			t.Errorf("%d %s written", n, table)
		}
	}
	if p := w.project(); p.LastSyncedSha.Valid {
		t.Errorf("last_synced_sha = %q, want NULL", p.LastSyncedSha.String)
	}
}

func TestSyncHundredsOfConfigs(t *testing.T) {
	w := newWorld(t)
	files := map[string]string{}
	history := map[string][]githubtest.Commit{}
	for i := range 300 {
		name := fmt.Sprintf("app-%03d", i)
		files["deploy/"+name+".yml"] = appconfigstest.Good(name)
		files["deploy/"+name+".version"] = "v3\n"
		var commits []githubtest.Commit
		for v := 3; v >= 1; v-- {
			sum := sha1.Sum([]byte(fmt.Sprintf("%s v%d", name, v)))
			commits = append(commits, githubtest.Commit{SHA: hex.EncodeToString(sum[:]), Content: fmt.Sprintf("v%d\n", v)})
		}
		history["deploy/"+name+".version"] = commits
	}
	w.setFiles(files, headA, history)

	if !w.sync(false) {
		t.Fatal("Sync = false")
	}
	if n := w.count(`SELECT count(*) FROM apps`); n != 300 {
		t.Errorf("%d apps, want 300", n)
	}
	if n := w.count(`SELECT count(*) FROM releases`); n != 900 {
		t.Errorf("%d releases, want 900", n)
	}
	if n := w.fake.Count("POST", "/graphql"); n > 9 {
		t.Errorf("%d GraphQL requests, want at most 9", n)
	}
	if n := w.fake.Count("GET", "/repos/example/infra/commits"); n != 300 {
		t.Errorf("%d commits requests, want 300", n)
	}
	if n := w.fake.Count("GET", "/repos/example/infra/contents/"); n != 0 {
		t.Errorf("%d contents requests, want none", n)
	}
}

// The snapshot is what v0.1 wrote, except that the apps rows' source_shas and
// the secret names are regenerated for the Kaji fixture. The JSON column
// shapes and the other tables are v0.1's.
func TestSyncOnAV01Database(t *testing.T) {
	w := worldOn(t, storetest.NewFromV01Synced(t))
	w.setRepo(nil, headA, map[string][]githubtest.Commit{versionFile: {{SHA: sha("c"), Content: "v42\n"}, {SHA: sha("b"), Content: "v41\n"}}})
	before := w.apps()

	// Migration 0002 reset last_synced_sha, so the head syncs once more, to
	// store each app's config text; after that it is synced.
	if !w.sync(false) {
		t.Fatal("Sync of a migrated v0.1 database = false, want true")
	}
	if w.sync(false) {
		t.Error("Sync of the head just synced = true, want false")
	}
	if !w.sync(true) {
		t.Fatal("forced Sync = false")
	}
	counts := map[string]int{"apps": 4, "servers": 5, "assignments": 7, "releases": 5, "secret_names": 4}
	for table, want := range counts {
		if n := w.count(`SELECT count(*) FROM ` + table); n != want {
			t.Errorf("%d %s, want %d", n, table, want)
		}
	}
	after := w.apps()
	if len(after) != len(before) {
		t.Fatalf("apps %d, want %d", len(after), len(before))
	}
	for i := range before {
		if after[i].ID != before[i].ID {
			t.Errorf("%s has id %d, was %d", words.AppName(after[i].Service, after[i].Destination), after[i].ID, before[i].ID)
		}
		if after[i].UpdatedAt != before[i].UpdatedAt {
			t.Errorf("%s updated_at moved: nothing in it changed", words.AppName(after[i].Service, after[i].Destination))
		}
	}
	if n := w.fake.Count("GET", "/repos/example/infra/commits"); n != 0 {
		t.Errorf("%d commits requests: the source_shas in the snapshot differ from Go's", n)
	}
}

func TestAProjectDeletedMidSync(t *testing.T) {
	w := newWorld(t)
	w.fake.OnRequest = func(r githubtest.Request) {
		if strings.HasPrefix(r.Path, "/repos/example/infra/git/trees/") {
			err := w.store.WriteTx(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`DELETE FROM projects WHERE id = ?`, w.projectID)
				return err
			})
			if err != nil {
				t.Error(err)
			}
		}
	}
	synced, err := w.syncer.Sync(w.ctx, w.projectID, false)
	if synced || err != nil {
		t.Errorf("Sync = %v, %v; want false, nil", synced, err)
	}
	if n := w.count(`SELECT count(*) FROM apps`); n != 0 {
		t.Errorf("%d apps written for a deleted project", n)
	}
}

func TestAMissingProjectIsNothingToDo(t *testing.T) {
	w := newWorld(t)
	synced, err := w.syncer.Sync(w.ctx, w.projectID+1, false)
	if synced || err != nil {
		t.Errorf("Sync = %v, %v; want false, nil", synced, err)
	}
}

// stubParser answers every parse with what it was given.
type stubParser struct {
	err         error
	message     string // each result's error message, when err is nil
	class, file string // each result's error class and file, when not ""
}

func (p stubParser) Parse(_ context.Context, _ map[string]string, entries []appconfigs.Entry) ([]appconfigs.Result, error) {
	if p.err != nil {
		return nil, p.err
	}
	results := make([]appconfigs.Result, len(entries))
	for i, e := range entries {
		file, class := cmp.Or(p.file, e.Path), cmp.Or(p.class, appconfigs.ErrorClass)
		results[i] = appconfigs.Result{Path: e.Path, Destination: e.Destination, Error: &store.ConfigError{Class: class, Message: p.message, File: &file}}
	}
	return results, nil
}

// mangledHost hands sync over-long, invalid UTF-8 text from Git.
type mangledHost struct{ githost.Host }

var mangled = "\xff" + strings.Repeat("é", 400) + "\xfe"

func (h mangledHost) Commits(ctx context.Context, repo githost.Repo, path string, limit int) ([]githost.Commit, error) {
	commits, err := h.Host.Commits(ctx, repo, path, limit)
	for i := range commits {
		commits[i].Message = "  " + mangled + "  \nbody"
		commits[i].Author = mangled
	}
	return commits, err
}

func (h mangledHost) FilesAt(ctx context.Context, repo githost.Repo, refs []githost.FileRef) (map[githost.FileRef]*string, error) {
	texts, err := h.Host.FilesAt(ctx, repo, refs)
	for ref := range texts {
		texts[ref] = ptr("\n" + mangled + "\n")
	}
	return texts, err
}

// Text from the repository and the parser goes into the database capped at
// 500 bytes and as valid UTF-8.
func TestUntrustedTextIsCapped(t *testing.T) {
	check := func(t *testing.T, what, text string) {
		t.Helper()
		if len(text) == 0 || len(text) > 500 || !utf8.ValidString(text) {
			t.Errorf("%s is %d bytes, valid UTF-8 %v: %q", what, len(text), utf8.ValidString(text), text)
		}
	}

	t.Run("config errors", func(t *testing.T) {
		w := newWorld(t)
		w.syncer.Parser = stubParser{message: mangled, class: mangled, file: mangled}
		w.sync(false)
		errs := w.project().ConfigErrors
		if len(errs) != 5 {
			t.Fatalf("config errors = %+v, want one per config", errs)
		}
		for _, e := range errs {
			check(t, "a config error", e.Message)
			check(t, "a config error's class", e.Class)
			if e.File == nil {
				t.Fatal("a config error lost its file")
			}
			check(t, "a config error's file", *e.File)
		}
	})

	t.Run("releases", func(t *testing.T) {
		w := newWorld(t)
		w.syncer.Git = mangledHost{w.syncer.Git}
		w.sync(false)
		web := w.app("web", "production")
		var version, message, author string
		if err := w.store.ReadDB().QueryRowContext(w.ctx, `SELECT version, message, author FROM releases WHERE app_id = ?`, web.ID).Scan(&version, &message, &author); err != nil {
			t.Fatal(err)
		}
		check(t, "the version", version)
		check(t, "the message", message)
		check(t, "the author", author)
		if strings.HasPrefix(version, " ") || strings.HasPrefix(message, " ") || strings.Contains(message, "body") {
			t.Errorf("version %q, message %q: want trimmed text and the first line", version, message)
		}
	})
}

func TestUnsynced(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	created := store.Time{Time: now.Add(-time.Minute)}
	if Unsynced(store.NullTime{}, created, now) {
		t.Error("a new project has the time of a first sync")
	}
	if !Unsynced(store.NullTime{}, created, now.Add(UnsyncedAfter)) {
		t.Error("a project whose first sync never finished is not unsynced")
	}
	checked := store.NullTime{Time: store.Time{Time: now}, Valid: true}
	if Unsynced(checked, store.Time{Time: now.Add(-time.Hour)}, now.Add(UnsyncedAfter)) {
		t.Error("read two minutes ago is unsynced")
	}
	if !Unsynced(checked, created, now.Add(UnsyncedAfter+time.Second)) {
		t.Error("not read for two minutes and a second is not unsynced")
	}
}

var _ Parser = appconfigs.Parser{}
var _ Parser = (*appconfigstest.CachedRunner)(nil)

// The files a node loads an app from are stored at sync: the base config, the
// destination's overlay, and never the version file.
func TestSyncStoresConfigFiles(t *testing.T) {
	w := newWorld(t)
	w.sync(false)

	web := w.app("web", "production")
	want := store.StringMap{
		"deploy/web.yml":            w.fixture["deploy/web.yml"],
		"deploy/web.production.yml": w.fixture["deploy/web.production.yml"],
	}
	if !maps.Equal(web.ConfigFiles, want) {
		t.Fatalf("web production config_files keys = %v, want %v", slices.Sorted(maps.Keys(web.ConfigFiles)), slices.Sorted(maps.Keys(want)))
	}
	cfg, err := appconfig.Load(web.ConfigFiles, web.ConfigPath, web.Destination)
	if err != nil {
		t.Fatalf("Load stored files: %v", err)
	}
	if cfg.App != web.Service || cfg.Destination != "production" {
		t.Errorf("loaded app, destination = %q, %q; want %q, production", cfg.App, cfg.Destination, web.Service)
	}

	api := w.app("api", "")
	if got := slices.Sorted(maps.Keys(api.ConfigFiles)); !slices.Equal(got, []string{api.ConfigPath}) {
		t.Errorf("api config_files keys = %v, want just %s", got, api.ConfigPath)
	}
	if _, err := appconfig.Load(api.ConfigFiles, api.ConfigPath, ""); err != nil {
		t.Errorf("Load api: %v", err)
	}
}

func TestSyncParseErrorKeepsConfigFiles(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	before := w.app("web", "production").ConfigFiles

	w.setRepo(map[string]*string{"deploy/web.production.yml": ptr("servers:\n  web:\n    hosts: web-1.example.com\n")}, sha("d"), nil)
	w.sync(false)

	if got := w.app("web", "production").ConfigFiles; !maps.Equal(got, before) {
		t.Errorf("config_files after a parse error = %v, want the last good %v", got, before)
	}
}

func TestSyncUpdatesConfigFiles(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	text := w.fixture["deploy/web.production.yml"] + "\n# touched\n"
	w.setRepo(map[string]*string{"deploy/web.production.yml": &text}, sha("d"), nil)
	w.sync(false)

	if got := w.app("web", "production").ConfigFiles["deploy/web.production.yml"]; got != text {
		t.Errorf("overlay text not updated: %q", got)
	}
}

// The migration resets last_synced_sha so apps synced before it get their
// config text on the next sync, with no new commit.
func TestSyncBackfillsConfigFilesAtTheSameHead(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	w.exec(`UPDATE apps SET config_files = '{}'`)
	w.exec(`UPDATE projects SET last_synced_sha = NULL`)

	if !w.sync(false) {
		t.Fatal("Sync = false, want true: a reset project syncs again")
	}
	web := w.app("web", "production")
	if _, err := appconfig.Load(web.ConfigFiles, web.ConfigPath, web.Destination); err != nil {
		t.Errorf("Load backfilled files: %v", err)
	}
}

func TestADroppedSecretNameTakesItsValue(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	// RAILS_MASTER_KEY is read only by the web configs; a sealed value with
	// no last_set_at goes with its name.
	w.exec(`INSERT INTO secret_values (project_id, name, nonce, ciphertext, created_at, updated_at) VALUES (?, 'RAILS_MASTER_KEY', x'00', x'00', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`, w.projectID)
	w.setRepo(map[string]*string{"deploy/web.yml": nil, "deploy/web.production.yml": nil, "deploy/web.staging.yml": nil, versionFile: nil}, sha("f"), nil)
	w.sync(false)
	if n := w.count(`SELECT count(*) FROM secret_names WHERE name = 'RAILS_MASTER_KEY'`); n != 0 {
		t.Fatalf("%d RAILS_MASTER_KEY names, want the name gone", n)
	}
	if n := w.count(`SELECT count(*) FROM secret_values WHERE name = 'RAILS_MASTER_KEY'`); n != 0 {
		t.Errorf("%d sealed values left behind by their name", n)
	}
}

// starConfig is an app whose web role runs on every node.
const starConfig = `app: edge
image: example/edge
servers:
  web:
    hosts: ["*"]
`

// nodesWorld is a nodes project with servers node-1 and node-2 (role node)
// and plain-1 (no role).
func nodesWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.exec(`UPDATE projects SET deploy_mode = 'nodes' WHERE id = ?`, w.projectID)
	for _, s := range []struct{ name, role string }{{"node-1", "node"}, {"node-2", "node"}, {"plain-1", ""}} {
		w.exec(`INSERT INTO servers (name, hostname, role, created_at, updated_at) VALUES (?, ?, ?, '2026-12-03 00:00:00', '2026-12-03 00:00:00')`, s.name, s.name, s.role)
	}
	return w
}

// assignedTo is the names of the servers the app is assigned to, sorted.
func (w *world) assignedTo(appID int64) []string {
	w.t.Helper()
	return w.strings(`SELECT servers.name FROM assignments JOIN servers ON servers.id = assignments.server_id
		WHERE assignments.app_id = ? ORDER BY servers.name`, appID)
}

func TestStarAssignsEveryNode(t *testing.T) {
	w := nodesWorld(t)
	w.setFiles(map[string]string{"deploy/edge.yml": starConfig}, sha("1"), nil)
	w.sync(false)
	if errs := w.project().ConfigErrors; len(errs) != 0 {
		t.Fatalf("config errors = %+v", errs)
	}
	if got, want := w.assignedTo(w.app("edge", "").ID), []string{"node-1", "node-2"}; !slices.Equal(got, want) {
		t.Errorf("assigned to %v, want %v", got, want)
	}
	if n := w.count(`SELECT count(*) FROM assignments WHERE role = 'web'`); n != 2 {
		t.Errorf("assignments = %d, want 2", n)
	}
}

func TestStarIsConfigErrorInCI(t *testing.T) {
	w := newWorld(t)
	w.exec(`INSERT INTO servers (name, hostname, role, created_at, updated_at) VALUES ('node-1', 'node-1', 'node', '2026-12-03 00:00:00', '2026-12-03 00:00:00')`)
	accessory := "app: tunnel\naccessories:\n  cf:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [\"*\"]\n"
	w.setFiles(map[string]string{"deploy/edge.yml": starConfig, "deploy/tunnel.yml": accessory}, sha("1"), nil)
	w.sync(false)
	errs := w.project().ConfigErrors
	if len(errs) != 2 {
		t.Fatalf("config errors = %+v, want 2", errs)
	}
	for _, e := range errs {
		if e.Message != `hosts: ["*"] works only in a project deploying with Meridian's servers` {
			t.Errorf("message = %q", e.Message)
		}
		if e.File == nil || !strings.HasPrefix(*e.File, "deploy/") {
			t.Errorf("file = %v", e.File)
		}
	}
	if w.hasApp("edge") || w.hasApp("tunnel") {
		t.Error("an app was recorded")
	}
	if n := w.count(`SELECT count(*) FROM assignments`); n != 0 {
		t.Errorf("assignments = %d, want 0", n)
	}
}

func TestStarNeverCreatesServerRow(t *testing.T) {
	for _, mode := range []string{"nodes", "ci"} {
		t.Run(mode, func(t *testing.T) {
			w := newWorld(t)
			w.exec(`UPDATE projects SET deploy_mode = ? WHERE id = ?`, mode, w.projectID)
			// No node yet, and an accessory listing "*" beside a named host.
			config := starConfig + "accessories:\n  cf:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [\"*\"]\n"
			w.setFiles(map[string]string{"deploy/edge.yml": config}, sha("1"), nil)
			w.sync(false)
			if errs := w.project().ConfigErrors; mode == "nodes" && len(errs) != 0 {
				t.Fatalf("config errors = %+v", errs)
			}
			if n := w.count(`SELECT count(*) FROM servers WHERE name = '*' OR hostname = '*'`); n != 0 {
				t.Errorf("servers named * = %d", n)
			}
			if n := w.count(`SELECT count(*) FROM servers`); n != 0 {
				t.Errorf("servers = %d, want 0", n)
			}
		})
	}
}

func TestStarKeepsNamedHosts(t *testing.T) {
	w := nodesWorld(t)
	config := starConfig + "  jobs:\n    hosts: [plain-1]\n"
	w.setFiles(map[string]string{"deploy/edge.yml": config}, sha("1"), nil)
	w.sync(false)
	got := w.strings(`SELECT servers.name || '/' || assignments.role FROM assignments JOIN servers ON servers.id = assignments.server_id ORDER BY 1`)
	if want := []string{"node-1/web", "node-2/web", "plain-1/jobs"}; !slices.Equal(got, want) {
		t.Errorf("assignments = %v, want %v", got, want)
	}
}

func TestNodeRoleRemovedDropsAssignments(t *testing.T) {
	w := nodesWorld(t)
	w.setFiles(map[string]string{"deploy/edge.yml": starConfig}, sha("1"), nil)
	w.sync(false)
	app := w.app("edge", "").ID

	w.exec(`UPDATE servers SET role = '' WHERE name = 'node-2'`)
	w.exec(`UPDATE servers SET role = 'node' WHERE name = 'plain-1'`)
	w.sync(true)
	if got, want := w.assignedTo(app), []string{"node-1", "plain-1"}; !slices.Equal(got, want) {
		t.Errorf("assigned to %v, want %v", got, want)
	}
}

// New app writes meridian.build_on_push into a nodes project's config: the
// app starts with Build on push and Deploy on push on. Only a new app: the
// switches are the operator's from then on.
func TestBuildOnPushLabelStartsTheSwitches(t *testing.T) {
	config := `app: shop
image: example/shop
servers:
  web:
    hosts: [node-1]
labels: { meridian.kind: node, meridian.source: acme/shop, meridian.build_on_push: "true" }
registry: { server: ghcr.io, username: example, password: REGISTRY_PASSWORD }
`
	switches := func(w *world) (bool, bool) {
		shop := w.app("shop", "")
		return shop.BuildOnPush, shop.DeployOnPush
	}
	w := nodesWorld(t)
	w.setFiles(map[string]string{"deploy/shop.yml": config}, sha("1"), nil)
	w.sync(false)
	if b, d := switches(w); !b || !d {
		t.Fatalf("new app: build %v, deploy %v; want both on", b, d)
	}
	// Turned off, they stay off at the next sync.
	w.exec(`UPDATE apps SET build_on_push = 0, deploy_on_push = 0`)
	w.setFiles(map[string]string{"deploy/shop.yml": config + "# changed\n"}, sha("2"), nil)
	w.sync(false)
	if b, d := switches(w); b || d {
		t.Errorf("synced again: build %v, deploy %v; want both still off", b, d)
	}

	// A ci project ignores the label.
	ci := newWorld(t)
	ci.setFiles(map[string]string{"deploy/shop.yml": config}, sha("1"), nil)
	ci.sync(false)
	if b, d := switches(ci); b || d {
		t.Errorf("ci: build %v, deploy %v; want both off", b, d)
	}
}
