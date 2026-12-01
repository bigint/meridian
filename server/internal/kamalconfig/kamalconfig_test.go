package kamalconfig_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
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
		Dir:       "/meridian/parser",
		Ruby:      "/usr/local/bin/ruby",
		ParseUser: "meridian-parse",
		Getenv:    func(k string) string { return getenv[k] },
	}

	env, argv := kamalconfig.Command(r, "/tmp/meridian-home-1")

	if want := []string{"PATH=/usr/bin:/bin"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env %q, want %q", env, want)
	}
	want := []string{
		"/usr/bin/sudo", "--non-interactive", "--user=meridian-parse",
		"/usr/bin/env", "--ignore-environment",
		"BUNDLE_PATH=/usr/local/bundle", "BUNDLE_GEMFILE=/meridian/parser/Gemfile",
		"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp/meridian-home-1", "LANG=C.UTF-8",
		"/usr/bin/timeout", "--signal=KILL", "60",
		"/usr/local/bin/ruby", "-rbundler/setup", "/meridian/parser/kamal-parse",
	}
	if !reflect.DeepEqual(argv, want) {
		t.Errorf("argv\n%q\nwant\n%q", argv, want)
	}
	if all := strings.Join(append(env, argv...), " "); strings.Contains(all, "SECRET_KEY_BASE") {
		t.Errorf("the command carries SECRET_KEY_BASE: %s", all)
	}
}

// `timeout` takes whole seconds, and 0 as no limit at all.
func TestTheParseUsersTimeoutIsWholeSecondsRoundedUp(t *testing.T) {
	for _, c := range []struct {
		timeout time.Duration
		want    string
	}{
		{1500 * time.Millisecond, "2"},
		{100 * time.Millisecond, "1"},
		{2 * time.Second, "2"},
	} {
		r := &kamalconfig.Runner{Dir: "/meridian/parser", Ruby: "/usr/local/bin/ruby", ParseUser: "meridian-parse", Timeout: c.timeout}
		_, argv := kamalconfig.Command(r, "/tmp/meridian-home-1")
		i := slices.Index(argv, "--signal=KILL")
		if i < 0 || argv[i+1] != c.want {
			t.Errorf("timeout %s: argv %q, want --signal=KILL %s", c.timeout, argv, c.want)
		}
	}
}

func TestCommandWithoutAParseUser(t *testing.T) {
	r := &kamalconfig.Runner{
		Dir:    "/meridian/parser",
		Ruby:   "/usr/local/bin/ruby",
		Getenv: func(k string) string { return map[string]string{"GEM_HOME": "/gems", "SECRET_KEY_BASE": "x"}[k] },
	}

	env, argv := kamalconfig.Command(r, "/tmp/meridian-home-1")

	wantEnv := []string{"GEM_HOME=/gems", "BUNDLE_GEMFILE=/meridian/parser/Gemfile", "PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp/meridian-home-1", "LANG=C.UTF-8"}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env %q, want %q", env, wantEnv)
	}
	if want := []string{"/usr/local/bin/ruby", "-rbundler/setup", "/meridian/parser/kamal-parse"}; !reflect.DeepEqual(argv, want) {
		t.Errorf("argv %q, want %q", argv, want)
	}
}

func TestParseRefusesADestinationThatIsntAName(t *testing.T) {
	// No ruby: a refused destination must be refused before anything would run.
	r := &kamalconfig.Runner{Dir: kamalconfigtest.Dir(t), Getenv: os.Getenv}
	files := map[string]string{"config/deploy.yml": good("x")}
	for _, d := range []string{"../x", "a b", "prod\n", "a/b", "a.b"} {
		_, err := r.Parse(context.Background(), files, []kamalconfig.Entry{{Path: "config/deploy.yml", Destination: ptr(d)}})
		parserError(t, err, "Refusing destination "+strconv.Quote(d)+": one is letters, digits, _ and -")
	}
	// No destination, an empty one and a plain name get as far as ruby.
	for _, d := range []*string{nil, ptr(""), ptr("staging_2-eu")} {
		_, err := r.Parse(context.Background(), files, []kamalconfig.Entry{{Path: "config/deploy.yml", Destination: d}})
		parserError(t, err, "Ruby isn't installed: Meridian needs it to read Kamal configs")
	}
}

// script writes an executable shell script holding body, and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeResult is what a stand-in parser prints for deploy/one.yml, with the
// service and image given as printf arguments.
const fakeResult = `{"configs":[{"path":"deploy/one.yml","destination":null,"service":"%s","image":"%s"}]}`

func TestEachParseHasAFreshHomeRemovedAfter(t *testing.T) {
	// Stands in for ruby: answers with its HOME and working directory.
	ruby := script(t, "cat >/dev/null\nprintf '"+fakeResult+"' \"$HOME\" \"$(pwd -P)\"\n")
	r := &kamalconfig.Runner{Dir: t.TempDir(), Ruby: ruby}

	var homes []string
	for range 2 {
		result, err := parseOne(t, r, context.Background(), good("x"))
		if err != nil {
			t.Fatal(err)
		}
		home, cwd := result.Service, result.Image
		// pwd -P resolves symbolic links, such as macOS's /var.
		if filepath.Base(cwd) != filepath.Base(home) || !strings.HasPrefix(filepath.Base(home), "meridian-home-") {
			t.Fatalf("HOME %q, working directory %q: want the same fresh directory", home, cwd)
		}
		if filepath.Dir(home) != filepath.Clean(os.TempDir()) {
			t.Fatalf("HOME %q is not in %q", home, os.TempDir())
		}
		if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("HOME %q is still there after the parse: %v", home, err)
		}
		homes = append(homes, home)
	}
	if homes[0] == homes[1] {
		t.Fatalf("two parses shared HOME %q", homes[0])
	}
}

func TestAParseHomeIsPrivateOrReadOnlyToTheParseUser(t *testing.T) {
	for _, c := range []struct {
		user string
		want fs.FileMode
	}{{"", 0o700}, {"meridian-parse", 0o555}} {
		home, err := kamalconfig.MakeHome(&kamalconfig.Runner{ParseUser: c.user})
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(home)
		os.Remove(home)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != c.want {
			t.Errorf("parse user %q: mode %o, want %o", c.user, got, c.want)
		}
	}
}

// fakeSudo stands in for sudo, with steps as the sweep's wait for each step.
// A parse (the command with env --ignore-environment) writes where it ran to
// the returned log and answers as the parser would; any other command, a
// sweep's, is written to the log, then runs sweep, a shell command.
func fakeSudo(t *testing.T, sweep string, steps time.Duration) (log string) {
	t.Helper()
	log = filepath.Join(t.TempDir(), "log")
	kamalconfig.StandInForSudo(t, script(t, `log=`+strconv.Quote(log)+`
case " $* " in
*" --ignore-environment "*)
	for a in "$@"; do case $a in HOME=*) home=${a#HOME=} ;; esac; done
	access=read-only; [ -w . ] && access=writable
	echo "parse in $(basename "$(pwd -P)"), HOME $(basename "$home"), $access" >>"$log"
	cat >/dev/null
	printf '`+fakeResult+`' fake example/fake
	exit 0 ;;
esac
shift 2
echo "$*" >>"$log"
`+sweep+"\n"), steps)
	return log
}

func readLog(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestTheParseUserIsSweptBeforeAndAfter(t *testing.T) {
	calls := fakeSudo(t, "exit 0", 5*time.Second)
	r := &kamalconfig.Runner{Dir: "/meridian/parser", Ruby: "/usr/local/bin/ruby", ParseUser: "parse-test"}

	result, err := parseOne(t, r, context.Background(), good("x"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Service != "fake" {
		t.Fatalf("got %+v", result)
	}

	lines := readLog(t, calls)
	kill := "/usr/bin/env kill -KILL -- -1"
	find := "/usr/bin/env find /tmp /var/tmp /dev/shm -mindepth 1 -user parse-test -delete"
	if len(lines) != 5 || lines[0] != kill || lines[1] != find || lines[3] != kill || lines[4] != find {
		t.Fatalf("sudo ran\n%s\nwant a kill and a find before the parse and after it", strings.Join(lines, "\n"))
	}
	var dir, home string
	if _, err := fmt.Sscanf(lines[2], "parse in %s HOME %s read-only", &dir, &home); err != nil ||
		strings.TrimSuffix(dir, ",") != strings.TrimSuffix(home, ",") || !strings.HasPrefix(dir, "meridian-home-") {
		t.Fatalf("the parse ran as %q: want it in its HOME, a fresh directory it can't write to", lines[2])
	}
}

func TestASweepThatFailsIsLogged(t *testing.T) {
	for _, c := range []struct {
		name, sweep string
		wait        time.Duration
		want        []string
	}{
		{"exits non-zero", "exit 3", 5 * time.Second,
			[]string{`msg="parse sweep failed" step="end processes" status=3`, `msg="parse sweep failed" step="delete files" status=3`}},
		{"times out", "sleep 2", 100 * time.Millisecond,
			[]string{`msg="parse sweep timed out; left behind" step="end processes"`, `msg="parse sweep timed out; left behind" step="delete files"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeSudo(t, c.sweep, c.wait)
			var log bytes.Buffer
			r := &kamalconfig.Runner{Dir: "/meridian/parser", Ruby: "/usr/local/bin/ruby", ParseUser: "parse-test",
				Log: slog.New(slog.NewTextHandler(&log, nil))}

			if _, err := parseOne(t, r, context.Background(), good("x")); err != nil {
				t.Fatal(err)
			}
			for _, want := range c.want {
				// Before the parse and after it.
				if n := strings.Count(log.String(), want); n != 2 {
					t.Errorf("log has %q %d times, want 2:\n%s", want, n, log.String())
				}
			}
			for _, secret := range []string{"/usr/bin/env", "-KILL", "-delete", "parse-test"} {
				if strings.Contains(log.String(), secret) {
					t.Errorf("the log carries %q:\n%s", secret, log.String())
				}
			}
		})
	}
}

func TestAParserThatCantStartIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	r := &kamalconfig.Runner{Dir: "/meridian/parser", Ruby: missing}
	_, err := parseOne(t, r, context.Background(), good("x"))
	var e *kamalconfig.Error
	if !errors.As(err, &e) || !strings.HasPrefix(e.Message, "Couldn't start the parser: ") {
		t.Fatalf("error %v (%T), want a *kamalconfig.Error saying the parser couldn't start", err, err)
	}

	// With a parse user, sudo is what can't start: the sweep before the
	// parse says so too.
	kamalconfig.StandInForSudo(t, missing, time.Second)
	var log bytes.Buffer
	r = &kamalconfig.Runner{Dir: "/meridian/parser", Ruby: "/usr/local/bin/ruby", ParseUser: "parse-test",
		Log: slog.New(slog.NewTextHandler(&log, nil))}
	_, err = parseOne(t, r, context.Background(), good("x"))
	if !errors.As(err, &e) || !strings.HasPrefix(e.Message, "Couldn't start the parser: ") {
		t.Fatalf("error %v (%T), want a *kamalconfig.Error saying the parser couldn't start", err, err)
	}
	if n := strings.Count(log.String(), `msg="parse sweep couldn't start"`); n != 2 {
		t.Fatalf("log has %d sweeps that couldn't start, want 2:\n%s", n, log.String())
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
