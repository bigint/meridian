package main

import (
	"bytes"
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/githost/githubtest"
	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/kamalconfig/kamalconfigtest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

func TestSetupCodeSubcommand(t *testing.T) {
	env := map[string]string{"SECRET_KEY_BASE": "test-secret"}
	var out, errs bytes.Buffer

	code := run(context.Background(), []string{"setup-code"}, func(k string) string { return env[k] }, &out, &errs)

	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if want := auth.SetupCode("test-secret") + "\n"; out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
	if errs.Len() != 0 {
		t.Fatalf("stderr = %q, want nothing", errs.String())
	}
}

// Errors go to stderr, so $(meridian setup-code) never captures one as the
// code.
func TestCommandErrorsGoToStderr(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"setup-code"}, 1, "SECRET_KEY_BASE is required"},
		{[]string{"nope"}, 2, `unknown command "nope"`},
	} {
		var out, errs bytes.Buffer
		code := run(context.Background(), tc.args, func(string) string { return "" }, &out, &errs)
		if code != tc.code || out.Len() != 0 || !strings.Contains(errs.String(), tc.want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit %d, no stdout, stderr with %q",
				tc.args, code, out.String(), errs.String(), tc.code, tc.want)
		}
	}
}

// parse-check's sweep ends whatever the parse user runs, a live server's
// parse included: the usage says so.
func TestUsageWarnsThatParseCheckInterruptsAServersParse(t *testing.T) {
	var out, errs bytes.Buffer
	run(context.Background(), []string{"help"}, func(string) string { return "" }, &out, &errs)
	text := strings.Join(strings.Fields(errs.String()), " ")
	if !strings.Contains(text, "usage: meridian") ||
		!strings.Contains(text, "beside a live server, it can interrupt that server's parse in flight, and the server's can interrupt it") {
		t.Fatalf("usage %q doesn't warn that parse-check and a live server interrupt each other's parse", errs.String())
	}
}

// Shutdown stops new syncs before requests drain: a request still running
// would otherwise hold the drain while syncs went on starting.
func TestDrainStopsSyncsFirst(t *testing.T) {
	syncsStopped := make(chan struct{})
	inRequest := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(inRequest)
		<-syncsStopped // a request that ends only once syncs have stopped
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	go func() {
		if resp, err := http.Get("http://" + ln.Addr().String()); err == nil {
			resp.Body.Close()
		}
	}()
	<-inRequest

	started := time.Now()
	if err := drain(srv, func() { close(syncsStopped) }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("the drain took %s: syncs were stopped after it", took)
	}
}

func TestStartupWarnsOfMissingRubyAndAnUnusableGitHubApp(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no ruby
	env := map[string]string{
		"MERIDIAN_URL":           "http://meridian.example.com",
		"SECRET_KEY_BASE":        "test-secret",
		"MERIDIAN_DATA_DIR":      t.TempDir(),
		"HTTP_PORT":              "0",
		"GITHUB_APP_ID":          "12345",
		"GITHUB_APP_PRIVATE_KEY": "not-a-key-but-secret",
	}
	var out syncBuffer
	var errs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- run(ctx, nil, func(k string) string { return env[k] }, &out, &errs) }()

	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "Meridian is listening") {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("log %q lacks the listening line", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	log := out.String()
	for _, want := range []string{
		`level=WARN msg="Ruby isn't on PATH: no Kamal config can be parsed"`,
		`level=WARN msg="the GitHub App settings can't be used" error="GITHUB_APP_PRIVATE_KEY isn't an RSA private key`,
	} {
		if strings.Count(log, want) != 1 {
			t.Errorf("log has %q %d times, want once:\n%s", want, strings.Count(log, want), log)
		}
	}
	if strings.Contains(log, "not-a-key-but-secret") {
		t.Fatalf("the key is in the log: %q", log)
	}
}

// syncBuffer is a bytes.Buffer the server's goroutines can write while the
// test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSetupCodeIsLoggedAtAnyLevel(t *testing.T) {
	env := map[string]string{
		"MERIDIAN_URL":       "http://meridian.example.com",
		"SECRET_KEY_BASE":    "test-secret",
		"MERIDIAN_DATA_DIR":  t.TempDir(),
		"MERIDIAN_LOG_LEVEL": "error",
		"HTTP_PORT":          "0",
	}
	var out syncBuffer
	var errs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- run(ctx, nil, func(k string) string { return env[k] }, &out, &errs) }()

	want := "Meridian setup code: " + auth.SetupCode("test-secret")
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), want) {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("log %q lacks %q", out.String(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit = %d, log %q", code, out.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run didn't return after its context ended")
	}
	if strings.Contains(out.String(), "Meridian is listening") {
		t.Fatalf("an info line got past MERIDIAN_LOG_LEVEL=error: %q", out.String())
	}
}

func TestParseCheck(t *testing.T) {
	kamalconfigtest.Runner(t) // fails, saying how to install them, without ruby or the gems
	// The process's own environment for everything else, as main passes it:
	// the passthrough variables (GEM_HOME under bin/ci) reach the parse.
	getenv := func(k string) string {
		if k == "MERIDIAN_PARSER_DIR" {
			return kamalconfigtest.Dir(t)
		}
		return os.Getenv(k)
	}

	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"parse-check"}, getenv, &out, &errs)
	want := "Parsed config/deploy.yml with Kamal 2.12.0: service web, image acme/web\n"
	if code != 0 || out.String() != want || errs.Len() != 0 {
		t.Fatalf("default config: exit %d, stdout %q, stderr %q; want 0 and %q", code, out.String(), errs.String(), want)
	}

	bad := filepath.Join(t.TempDir(), "deploy.yml")
	if err := os.WriteFile(bad, []byte("service: web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errs.Reset()
	code = run(context.Background(), []string{"parse-check", bad}, getenv, &out, &errs)
	if code != 1 || out.Len() != 0 || !strings.HasPrefix(errs.String(), "meridian: config/deploy.yml") {
		t.Fatalf("bad config: exit %d, stdout %q, stderr %q; want 1 and a located error", code, out.String(), errs.String())
	}
}

func TestGitHubConfig(t *testing.T) {
	load := func(env map[string]string) config.Config {
		env["MERIDIAN_URL"], env["SECRET_KEY_BASE"] = "http://meridian.example.com", "test-secret"
		cfg, err := config.Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	key := `-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----`
	wantKey := "-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----"

	both := githubConfig(load(map[string]string{
		"GITHUB_APP_ID": "123", "GITHUB_APP_PRIVATE_KEY": key, "GITHUB_TOKEN": "ghp_test", "GITHUB_API_URL": "http://github.example.com/api/",
	}))
	if both.AppID != "123" || both.PrivateKey != wantKey || both.Token != "ghp_test" || both.APIURL != "http://github.example.com/api/" {
		t.Fatalf("mapping = %#v", both)
	}
	if both.Mode() != githost.ModeApp {
		t.Fatalf("with both, mode = %q, want app", both.Mode())
	}

	token := githubConfig(load(map[string]string{"GITHUB_TOKEN": "ghp_test"}))
	if token.Mode() != githost.ModeToken || token.APIURL != "https://api.github.com/" {
		t.Fatalf("token only: mode %q, API %q", token.Mode(), token.APIURL)
	}
	onlyID := githubConfig(load(map[string]string{"GITHUB_APP_ID": "123", "GITHUB_TOKEN": "ghp_test"}))
	if onlyID.Mode() != githost.ModeToken {
		t.Fatalf("one App variable and a token: mode %q, want token", onlyID.Mode())
	}
	if none := githubConfig(load(map[string]string{})); none.Mode() != githost.ModeNone {
		t.Fatalf("nothing set: mode %q, want none", none.Mode())
	}
}

// serveProject runs the server over a data directory holding a project for
// example/infra, with env added, until check says the database is as wanted
// (within 30 seconds); then it cancels, and returns run's exit status and log.
func serveProject(t *testing.T, env map[string]string, check func(db.Project, int) bool) (int, string, db.Project) {
	t.Helper()
	kamalconfigtest.Runner(t) // fails, saying how to install them, without ruby or the gems
	dir := t.TempDir()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(dir, "production.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, st); err != nil {
		t.Fatal(err)
	}
	now := store.Time{Time: time.Now().UTC()}
	err = st.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := db.New(tx).CreateProject(ctx, db.CreateProjectParams{
			Name: "Infra", GitHost: "github", RepoFullName: "example/infra", DefaultBranch: "main",
			ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: now, UpdatedAt: now,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	all := map[string]string{
		"MERIDIAN_URL": "http://meridian.example.com", "SECRET_KEY_BASE": "test-secret",
		"MERIDIAN_DATA_DIR": dir, "HTTP_PORT": "0", "MERIDIAN_PARSER_DIR": kamalconfigtest.Dir(t),
		// Set, so a developer's own GitHub settings never reach the server
		// under test, and never GitHub.
		"GITHUB_APP_ID": "", "GITHUB_APP_PRIVATE_KEY": "", "GITHUB_TOKEN": "", "GITHUB_API_URL": "",
	}
	for k, v := range env {
		all[k] = v
	}
	// Only what the parse needs comes from the process: where ruby and the
	// gems are. Nothing else, GitHub's settings above all, is read from it.
	inherited := append([]string{"PATH", "HOME"}, kamalconfig.PassthroughEnv...)
	getenv := func(k string) string {
		if v, ok := all[k]; ok {
			return v
		}
		if slices.Contains(inherited, k) {
			return os.Getenv(k)
		}
		return ""
	}
	var out syncBuffer
	var errs bytes.Buffer
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- run(runCtx, nil, getenv, &out, &errs) }()

	var project db.Project
	var apps int
	deadline := time.Now().Add(30 * time.Second)
	for {
		read, err := store.Open(ctx, filepath.Join(dir, "production.sqlite3"))
		if err != nil {
			t.Fatal(err)
		}
		q := db.New(read.ReadDB())
		project, err = q.GetProject(ctx, 1)
		if err == nil {
			var list []db.App
			if list, err = q.ListAppsByProject(ctx, 1); err == nil {
				apps = len(list)
			}
		}
		read.Close()
		if err == nil && check(project, apps) {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("not synced as wanted in 30 seconds: %+v, %d apps; log %q", project, apps, out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		return code, out.String(), project
	case <-time.After(15 * time.Second):
		t.Fatal("run didn't return after its context ended")
		return 0, "", project
	}
}

func TestServeSyncsAProject(t *testing.T) {
	files, err := githubtest.FilesFromDir(githubtest.InfraDir(t))
	if err != nil {
		t.Fatal(err)
	}
	fake := githubtest.New()
	fake.PersonalToken = "ghp_test"
	fake.SetRepo("example/infra", githubtest.Repo{Files: files})
	gh := httptest.NewServer(fake)
	defer gh.Close()

	code, log, project := serveProject(t, map[string]string{
		"GITHUB_TOKEN": "ghp_test", "GITHUB_API_URL": gh.URL + "/",
	}, func(p db.Project, apps int) bool { return apps == 4 && p.CheckedAt.Valid })
	if code != 0 {
		t.Fatalf("exit = %d, log %q", code, log)
	}
	if project.SyncError.Valid {
		t.Fatalf("sync_error = %q", project.SyncError.String)
	}
	if strings.Contains(log, "ghp_test") {
		t.Fatalf("the token is in the log: %q", log)
	}
}

// Without GitHub settings the server still starts, and a sync keeps why it
// can't read the repository.
func TestServeWithoutGitHubKeepsASyncError(t *testing.T) {
	code, log, project := serveProject(t, nil, func(p db.Project, _ int) bool { return p.SyncError.Valid })
	if code != 0 {
		t.Fatalf("exit = %d, log %q", code, log)
	}
	if !strings.Contains(project.SyncError.String, "GitHub isn't connected") {
		t.Fatalf("sync_error = %q", project.SyncError.String)
	}
}
