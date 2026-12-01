package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/kamalconfig/kamalconfigtest"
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
