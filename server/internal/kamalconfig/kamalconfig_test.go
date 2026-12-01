package kamalconfig_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/kamalconfig/kamalconfigtest"
	"github.com/bigint/meridian/server/internal/store"
)

// fixture reads server/testdata/infra, the infra repository the tests sync,
// into a map of path to content.
func fixture(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", "infra")
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

var good = kamalconfigtest.Good

func ptr[T any](v T) *T { return &v }

// fixtureEntries are the fixture's configs, in the order a sync lists them.
var fixtureEntries = []kamalconfig.Entry{
	{Path: "deploy/api.yml"},
	{Path: "deploy/blog.yml"},
	{Path: "deploy/broken.yml"},
	{Path: "deploy/web.yml", Destination: ptr("production")},
	{Path: "deploy/web.yml", Destination: ptr("staging")},
}

// parseOne parses a single config at deploy/<name>.yml.
func parseOne(t *testing.T, r *kamalconfig.Runner, ctx context.Context, config string) (kamalconfig.Result, error) {
	t.Helper()
	results, err := r.Parse(ctx, map[string]string{"deploy/one.yml": config}, []kamalconfig.Entry{{Path: "deploy/one.yml"}})
	if err != nil {
		return kamalconfig.Result{}, err
	}
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	return results[0], nil
}

// parserError fails the test unless err is a *kamalconfig.Error saying want.
func parserError(t *testing.T, err error, want string) {
	t.Helper()
	var e *kamalconfig.Error
	if !errors.As(err, &e) || e.Message != want {
		t.Fatalf("error %v (%T), want *kamalconfig.Error %q", err, err, want)
	}
	if e.Error() != want {
		t.Fatalf("Error() = %q, want %q", e.Error(), want)
	}
}

func TestParseFixtureRepository(t *testing.T) {
	results, err := kamalconfigtest.Runner(t).Parse(context.Background(), fixture(t), fixtureEntries)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 5 {
		t.Fatalf("%d results, want 5", len(results))
	}
	for i, r := range results {
		e := fixtureEntries[i]
		if r.Path != e.Path || !reflect.DeepEqual(r.Destination, e.Destination) {
			t.Fatalf("result %d is %s %v, want %s %v", i, r.Path, r.Destination, e.Path, e.Destination)
		}
	}

	api := results[0]
	if api.Error != nil || api.Service != "api" || api.Image != "example/api" {
		t.Fatalf("api: %+v", api)
	}
	if want := (store.Strings{"api.example.com"}); !reflect.DeepEqual(api.Hostnames, want) {
		t.Errorf("api hostnames %q, want %q", api.Hostnames, want)
	}
	if want := (store.Strings{"API_TOKEN_PRODUCTION", "DATABASE_URL", "KAMAL_REGISTRY_PASSWORD"}); !reflect.DeepEqual(api.Secrets, want) {
		t.Errorf("api secrets %q, want %q", api.Secrets, want)
	}
	wantDB := store.Accessories{{Name: "db", Service: "api-db", Image: "postgres:17", Hosts: []string{"db-1.example.com"}, Secrets: []string{}}}
	if !reflect.DeepEqual(api.Accessories, wantDB) {
		t.Errorf("api accessories %+v, want %+v", api.Accessories, wantDB)
	}

	web := results[3]
	if web.Error != nil || web.Service != "web" {
		t.Fatalf("web production: %+v", web)
	}
	if want := (store.Strings{"shop.example.com"}); !reflect.DeepEqual(web.Hostnames, want) {
		t.Errorf("web hostnames %q, want %q", web.Hostnames, want)
	}
	// In Kamal's order, which is its own.
	roles := map[string]store.Role{}
	for _, role := range web.Roles {
		roles[role.Name] = role
	}
	wantRoles := map[string]store.Role{
		"web": {Name: "web", Hosts: []string{"web-1.example.com", "web-2.example.com"}, Proxy: true},
		"job": {Name: "job", Hosts: []string{"jobs-1.example.com"}, Proxy: false},
	}
	if len(web.Roles) != 2 || !reflect.DeepEqual(roles, wantRoles) {
		t.Errorf("web roles %+v, want %+v", web.Roles, wantRoles)
	}

	broken := results[2].Error
	if broken == nil {
		t.Fatalf("broken parsed: %+v", results[2])
	}
	if broken.Class != "Kamal::ConfigurationError" || broken.File == nil || *broken.File != "deploy/broken.yml" ||
		broken.Line == nil || *broken.Line != 6 || !strings.Contains(broken.Message, "servers/web/hosts: should be an array") {
		t.Errorf("broken: %+v (file %v, line %v)", broken, broken.File, broken.Line)
	}
}

func TestParseSyntaxErrorInDestinationNamesThatFile(t *testing.T) {
	files := fixture(t)
	files["deploy/web.staging.yml"] = "servers:\n  web:\n    - staging-1.example.com\nproxy: [unclosed\n"

	results, err := kamalconfigtest.Runner(t).Parse(context.Background(), files, fixtureEntries)
	if err != nil {
		t.Fatal(err)
	}
	var found *store.ConfigError
	for _, r := range results {
		if r.Error != nil && r.Error.Class == "Psych::SyntaxError" {
			found = r.Error
		}
	}
	if found == nil {
		t.Fatalf("no Psych::SyntaxError in %+v", results)
	}
	if found.File == nil || *found.File != "deploy/web.staging.yml" || found.Line == nil || *found.Line != 4 {
		t.Fatalf("syntax error at %v:%v, want deploy/web.staging.yml:4", found.File, found.Line)
	}
}

func TestParseCannotSeeEnvironment(t *testing.T) {
	t.Setenv("GITHUB_APP_ID", "12345")
	t.Setenv("SECRET_KEY_BASE", "not-for-the-parser")
	t.Setenv("MERIDIAN_CANARY", "1")
	r := kamalconfigtest.Runner(t)
	for _, k := range []string{"GITHUB_APP_ID", "SECRET_KEY_BASE", "MERIDIAN_CANARY"} {
		if r.Getenv(k) == "" {
			t.Fatalf("Getenv(%q) is empty: the test proves nothing", k)
		}
	}

	config := strings.Replace(good("envy"), "image: example/envy\n",
		`image: example/<%= ENV.fetch("GITHUB_APP_ID", "none") %>`+"\n"+
			`labels: { seen: "none<%= ENV.keys.grep(/GITHUB|SECRET|MERIDIAN/).join(",") %>" }`+"\n", 1)
	result, err := parseOne(t, r, context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	if result.Error != nil {
		t.Fatalf("config error: %+v", result.Error)
	}
	if result.Image != "example/none" || result.Labels["seen"] != "none" {
		t.Fatalf("the parse saw the environment: image %q, labels %q", result.Image, result.Labels)
	}
}

func TestParseSurvivesAConfigThatPrints(t *testing.T) {
	config := `<% puts "rendering chatty"; system("echo", "from a command") %>` + "\n" + good("chatty")
	result, err := parseOne(t, kamalconfigtest.Runner(t), context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	if result.Error != nil || result.Service != "chatty" {
		t.Fatalf("got %+v, error %+v", result, result.Error)
	}
}

func TestParseSurvivesAFloodOfOutput(t *testing.T) {
	config := `<% $stdout.write("x" * 5_000_000) %>` + "\n" + good("loud")
	result, err := parseOne(t, kamalconfigtest.Runner(t), context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	if result.Error != nil || result.Service != "loud" {
		t.Fatalf("got %+v, error %+v", result, result.Error)
	}
}

func TestParseReportsAParserThatExitsWithoutAResult(t *testing.T) {
	_, err := parseOne(t, kamalconfigtest.Runner(t), context.Background(), "<% exit!(0) %>\nservice: gone\n")
	parserError(t, err, "The parser exited without a result")
}

func TestParseTimesOut(t *testing.T) {
	r := kamalconfigtest.Runner(t)
	r.Timeout = 2 * time.Second

	started := time.Now()
	_, err := parseOne(t, r, context.Background(), "<% sleep 60 %>\n"+good("slow"))
	parserError(t, err, "Parsing timed out after 2 seconds")
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("took %s, want under 10s", took)
	}
}

func TestParseKillsWhatAConfigLeavesRunning(t *testing.T) {
	// A sleep no other process runs, short enough that a failed run leaves
	// nothing behind for long; and killed here whatever the outcome.
	const leftover = "sleep 59.0417"
	t.Cleanup(func() { _ = exec.Command("pkill", "-KILL", "-f", leftover).Run() })

	config := `<% spawn("sleep", "59.0417") %>` + "\n" + good("forker")
	started := time.Now()
	result, err := parseOne(t, kamalconfigtest.Runner(t), context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	if result.Error != nil || result.Service != "forker" {
		t.Fatalf("got %+v, error %+v", result, result.Error)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("took %s, want under 5s", took)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		out, _ := exec.Command("pgrep", "-f", leftover).Output()
		if len(strings.TrimSpace(string(out))) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running 2s after the parse: pids %s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestParseRunsOneAtATime(t *testing.T) {
	r := kamalconfigtest.Runner(t)
	started := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = r.Parse(context.Background(),
				map[string]string{"deploy/one.yml": "<% sleep 1 %>\n" + good("turn")},
				[]kamalconfig.Entry{{Path: "deploy/one.yml"}})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(started); took < 3*time.Second {
		t.Fatalf("three one-second parses took %s: they overlapped", took)
	}
}

func TestParseStopsWithItsContext(t *testing.T) {
	r := kamalconfigtest.Runner(t) // its first call parses: before the timer starts
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)

	started := time.Now()
	_, err := parseOne(t, r, ctx, "<% sleep 60 %>\n"+good("stopped"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
	var e *kamalconfig.Error
	if errors.As(err, &e) {
		t.Fatalf("error is a *kamalconfig.Error: %v", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("took %s, want under 5s", took)
	}
}

// escapeGroup is ERB that moves the parser out of its own process group into
// its parent's, where a kill of the parse's group misses it, after writing
// its pid to pidfile. It sleeps a minute at most.
func escapeGroup(pidfile string) string {
	return `<% File.write(` + strconv.Quote(pidfile) + `, Process.pid.to_s); ` +
		`Process.setpgid(0, Process.getpgid(Process.ppid)); sleep 60 %>` + "\n" + good("escaped")
}

// escapedPid returns the pid the escapeGroup ERB wrote, and kills that
// process when the test ends in case the parse didn't.
func escapedPid(t *testing.T, pidfile string) int {
	t.Helper()
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatalf("the config didn't run: %v", err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// assertGone fails the test unless pid no longer runs.
func assertGone(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the parser (pid %d) still runs: %v", pid, err)
	}
}

func killEscaped(t *testing.T, pidfile string) {
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidfile); err == nil {
			if pid, err := strconv.Atoi(string(b)); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

func TestParseTimesOutAParserThatLeftItsGroup(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	killEscaped(t, pidfile)
	r := kamalconfigtest.Runner(t)
	r.Timeout = 2 * time.Second

	started := time.Now()
	_, err := parseOne(t, r, context.Background(), escapeGroup(pidfile))
	parserError(t, err, "Parsing timed out after 2 seconds")
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("took %s, want under 10s", took)
	}
	assertGone(t, escapedPid(t, pidfile))
}

func TestParseStopsAParserThatLeftItsGroup(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	killEscaped(t, pidfile)
	r := kamalconfigtest.Runner(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(time.Second, cancel)

	started := time.Now()
	_, err := parseOne(t, r, ctx, escapeGroup(pidfile))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("took %s, want under 5s", took)
	}
	assertGone(t, escapedPid(t, pidfile))
}

func TestParseRefusesEntriesNotAmongTheFiles(t *testing.T) {
	// No ruby: a refused entry must be refused before anything would run.
	r := &kamalconfig.Runner{Dir: kamalconfigtest.Dir(t), Getenv: os.Getenv}
	for _, p := range []string{"../../etc/passwd", "deploy/other.yml"} {
		_, err := r.Parse(context.Background(), map[string]string{"config/deploy.yml": good("x")}, []kamalconfig.Entry{{Path: p}})
		parserError(t, err, "Refusing config not among the files: "+p)
	}
}

func TestParseRefusesPathsOutsideCheckout(t *testing.T) {
	// No ruby: a refused path must be refused before anything would run.
	r := &kamalconfig.Runner{Dir: kamalconfigtest.Dir(t), Getenv: os.Getenv}
	for _, p := range []string{"../x.yml", "/etc/passwd", "a/../../x.yml", "~/x.yml", ""} {
		_, err := r.Parse(context.Background(), map[string]string{p: good("x")}, []kamalconfig.Entry{{Path: p}})
		parserError(t, err, "Refusing path outside checkout: "+p)
	}
	for _, p := range []string{"deploy/web.yml", "deploy/../web.yml"} {
		if !kamalconfig.InsideCheckout(p) {
			t.Errorf("InsideCheckout(%q) = false", p)
		}
	}
	if kamalconfig.InsideCheckout("deploy/\x00.yml") {
		t.Error("a path with a NUL byte is inside the checkout")
	}
}

func TestParseWithoutRuby(t *testing.T) {
	r := &kamalconfig.Runner{Dir: kamalconfigtest.Dir(t), Getenv: os.Getenv}
	_, err := parseOne(t, r, context.Background(), good("x"))
	parserError(t, err, "Ruby isn't installed: Meridian needs it to read Kamal configs")
}

func TestCommandForTheParseUser(t *testing.T) {
	getenv := map[string]string{"BUNDLE_PATH": "/usr/local/bundle", "SECRET_KEY_BASE": "x"}
	r := &kamalconfig.Runner{
		Dir:       "/rails/parser",
		Ruby:      "/usr/local/bin/ruby",
		ParseUser: "meridian-parse",
		Getenv:    func(k string) string { return getenv[k] },
	}

	env, argv := kamalconfig.Command(r)

	if want := []string{"PATH=/usr/bin:/bin"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env %q, want %q", env, want)
	}
	want := []string{
		"/usr/bin/sudo", "--non-interactive", "--user=meridian-parse",
		"/usr/bin/env", "--ignore-environment",
		"BUNDLE_PATH=/usr/local/bundle", "BUNDLE_GEMFILE=/rails/parser/Gemfile",
		"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + os.TempDir(), "LANG=C.UTF-8",
		"/usr/bin/timeout", "--signal=KILL", "60",
		"/usr/local/bin/ruby", "-rbundler/setup", "/rails/parser/kamal-parse",
	}
	if !reflect.DeepEqual(argv, want) {
		t.Errorf("argv\n%q\nwant\n%q", argv, want)
	}
	if all := strings.Join(append(env, argv...), " "); strings.Contains(all, "SECRET_KEY_BASE") {
		t.Errorf("the command carries SECRET_KEY_BASE: %s", all)
	}
}

func TestCommandWithoutAParseUser(t *testing.T) {
	r := &kamalconfig.Runner{
		Dir:    "/rails/parser",
		Ruby:   "/usr/local/bin/ruby",
		Getenv: func(k string) string { return map[string]string{"GEM_HOME": "/gems", "SECRET_KEY_BASE": "x"}[k] },
	}

	env, argv := kamalconfig.Command(r)

	wantEnv := []string{"GEM_HOME=/gems", "BUNDLE_GEMFILE=/rails/parser/Gemfile", "PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + os.TempDir(), "LANG=C.UTF-8"}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env %q, want %q", env, wantEnv)
	}
	if want := []string{"/usr/local/bin/ruby", "-rbundler/setup", "/rails/parser/kamal-parse"}; !reflect.DeepEqual(argv, want) {
		t.Errorf("argv %q, want %q", argv, want)
	}
}

func TestVersionReadsTheLockfile(t *testing.T) {
	v, err := kamalconfig.Version(kamalconfigtest.Dir(t))
	if err != nil || v != "2.12.0" {
		t.Fatalf("Version = %q, %v; want 2.12.0", v, err)
	}
}

func TestCachedRunnerParsesOnce(t *testing.T) {
	c := kamalconfigtest.Cached(t)
	files := map[string]string{"deploy/one.yml": good("cached")}
	entries := []kamalconfig.Entry{{Path: "deploy/one.yml"}}

	first, err := c.Parse(context.Background(), files, entries)
	if err != nil {
		t.Fatal(err)
	}
	first[0].Service = "changed by a caller"
	started := time.Now()
	second, err := c.Parse(context.Background(), files, entries)
	if err != nil {
		t.Fatal(err)
	}
	if second[0].Service != "cached" {
		t.Fatalf("second parse got %q: callers share results", second[0].Service)
	}
	if took := time.Since(started); took > 100*time.Millisecond {
		t.Fatalf("second parse took %s: it wasn't cached", took)
	}
	if c.Calls() != 2 {
		t.Fatalf("Calls() = %d, want 2", c.Calls())
	}
}
