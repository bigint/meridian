package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/store"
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

// Shutdown stops the scheduler before requests drain: a request still
// running would otherwise hold the drain while scheduled tasks went on
// starting.
func TestDrainStopsTheSchedulerFirst(t *testing.T) {
	schedulerStopped := make(chan struct{})
	inRequest := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(inRequest)
		<-schedulerStopped // a request that ends only once the scheduler has stopped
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
	if err := drain(srv, func() { close(schedulerStopped) }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("the drain took %s: the scheduler was stopped after it", took)
	}
}

func TestStartupWarnsOfAnUnusableGitHubApp(t *testing.T) {
	env := map[string]string{
		"MERIDIAN_URL":           "http://meridian.example.com",
		"SECRET_KEY_BASE":        "test-secret",
		"MERIDIAN_DATA_DIR":      t.TempDir(),
		"PORT":                   "0",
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
		`level=WARN msg="the GitHub App settings can't be used" error="GITHUB_APP_PRIVATE_KEY isn't an RSA private key`,
	} {
		if strings.Count(log, want) != 1 {
			t.Errorf("log has %q %d times, want once:\n%s", want, strings.Count(log, want), log)
		}
	}
	if strings.Contains(log, "not-a-key-but-secret") {
		t.Fatalf("the key is in the log: %q", log)
	}
	if strings.Contains(strings.ToLower(log), "ruby") || strings.Contains(strings.ToLower(log), "kamal") {
		t.Fatalf("the log names Ruby or Kamal: %q", log)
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
		"PORT":               "0",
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

// join-token makes a one-time join token in the database the installer's
// Meridian uses; joining with it works once.
func TestJoinTokenSubcommand(t *testing.T) {
	env := map[string]string{"MERIDIAN_DATA_DIR": t.TempDir()}
	getenv := func(k string) string { return env[k] }
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"join-token", "--roles", "control,builder"}, getenv, &out, &errs); code != 0 {
		t.Fatalf("exit = %d, stderr %q", code, errs.String())
	}
	token := strings.TrimSpace(out.String())
	if !strings.HasPrefix(token, "meridian_join_") {
		t.Fatalf("token = %q", token)
	}
	st, err := store.Open(context.Background(), filepath.Join(env["MERIDIAN_DATA_DIR"], "production.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	res, err := join.Join(context.Background(), st, nodeapi.JoinRequest{Token: token, Hostname: "c", MachineID: "m", PublicIP: "203.0.113.5", WGPublicKey: "k"}, time.Now())
	if err != nil || strings.Join(res.Roles, ",") != "control,builder" {
		t.Fatalf("join: %+v, %v", res, err)
	}

	errs.Reset()
	if code := run(context.Background(), []string{"join-token", "--roles", "web"}, getenv, &out, &errs); code != 2 || !strings.Contains(errs.String(), "isn't a role") {
		t.Fatalf("bad role: exit %d, stderr %q", code, errs.String())
	}
}
