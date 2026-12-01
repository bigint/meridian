package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/config"
)

// buildChild compiles testdata/child once per test into a temporary directory.
func buildChild(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "child")
	out, err := exec.Command("go", "build", "-o", bin, "./testdata/child").CombinedOutput()
	if err != nil {
		t.Fatalf("build child: %v\n%s", err, out)
	}
	return bin
}

// freePort returns a loopback port nothing listens on right now.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

// startSupervisor runs a Supervisor over the test child until the test ends.
// It returns the Supervisor and a channel that receives Run's result.
func startSupervisor(t *testing.T) (*Supervisor, context.CancelFunc, <-chan error) {
	t.Helper()
	port := freePort(t)
	s := &Supervisor{
		Command: []string{buildChild(t)},
		Env:     []string{"PORT=" + port},
		Token:   "test-token",
		Dir:     t.TempDir(),
		Probe:   "http://127.0.0.1:" + port + "/",
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		done <- s.Run(ctx)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(15 * time.Second):
			t.Error("Run didn't return after the test")
		}
	})
	return s, cancel, done
}

func waitFor(t *testing.T, what string, within time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what, within)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestSupervisorBecomesReady(t *testing.T) {
	s, _, _ := startSupervisor(t)
	waitFor(t, "Ready", 5*time.Second, s.Ready)
}

func TestSupervisorPassesTheTokenOnStdin(t *testing.T) {
	s, _, _ := startSupervisor(t)
	waitFor(t, "Ready", 5*time.Second, s.Ready)

	res, err := http.Get(s.Probe)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "test-token" {
		t.Fatalf("the child read %q from its stdin, want test-token", got)
	}
}

func TestSupervisorRestartsADeadChild(t *testing.T) {
	s, _, _ := startSupervisor(t)
	waitFor(t, "Ready", 5*time.Second, s.Ready)

	pid := s.pid()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "not Ready after the kill", 5*time.Second, func() bool { return !s.Ready() })
	waitFor(t, "Ready again", 5*time.Second, s.Ready)
	if s.pid() == pid {
		t.Fatal("the same process is still the child")
	}
}

func TestSupervisorStopsChildByClosingStdin(t *testing.T) {
	s, cancel, done := startSupervisor(t)
	waitFor(t, "Ready", 5*time.Second, s.Ready)
	pid := s.pid()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run didn't return within 10 seconds")
	}
	if alive(pid) {
		t.Fatalf("child %d is still running", pid)
	}
	if s.Ready() {
		t.Fatal("still Ready after stopping")
	}
}

func TestSupervisorWithoutCommandReportsTheProbe(t *testing.T) {
	port := freePort(t)
	s := &Supervisor{Probe: "http://127.0.0.1:" + port + "/"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() { cancel(); <-done }()

	time.Sleep(600 * time.Millisecond)
	if s.Ready() {
		t.Fatal("Ready with nothing listening")
	}
	child := exec.Command(buildChild(t))
	child.Env = []string{"PORT=" + port}
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); child.Wait() }()
	if _, err := io.WriteString(stdin, "test-token\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Ready", 5*time.Second, s.Ready)
}

func testConfig(t *testing.T, env map[string]string) config.Config {
	t.Helper()
	base := map[string]string{
		"MERIDIAN_URL":            "https://meridian.example.com",
		"SECRET_KEY_BASE":         "test-secret",
		"MERIDIAN_INTERNAL_TOKEN": "test-token",
		"MERIDIAN_VERSION":        "1.2.3",
		"MERIDIAN_WEB_DIR":        "/srv/web",
		"HTTP_PORT":               "3000",
	}
	for k, v := range env {
		base[k] = v
	}
	cfg, err := config.Load(func(k string) string { return base[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCommandEnvironmentIsExact(t *testing.T) {
	t.Setenv("SECRET_KEY_BASE", "parent-secret")
	t.Setenv("GITHUB_TOKEN", "parent-token")
	argv, env := Command(testConfig(t, nil))

	want := []string{
		"NODE_ENV=production",
		"PORT=3001",
		"HOSTNAME=127.0.0.1",
		"MERIDIAN_API_URL=http://127.0.0.1:3000",
		"MERIDIAN_VERSION=1.2.3",
		"PATH=/usr/local/bin:/usr/bin:/bin",
	}
	if len(env) != 6 || !slices.Equal(env, want) {
		t.Fatalf("env = %q, want the six %q", env, want)
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "SECRET_KEY_BASE") || strings.HasPrefix(kv, "GITHUB_") {
			t.Fatalf("env carries %q", kv)
		}
	}
	if len(argv) != 2 || filepath.Base(argv[0]) != "node" || argv[1] != "/srv/web/start.mjs" {
		t.Fatalf("argv = %q, want node /srv/web/start.mjs", argv)
	}
	assertNoToken(t, argv, env)
}

// assertNoToken fails if the internal token, or its variable, is in argv or
// env: both are readable by other users through /proc.
func assertNoToken(t *testing.T, argv, env []string) {
	t.Helper()
	for _, s := range slices.Concat(argv, env) {
		if strings.Contains(s, "test-token") || strings.Contains(s, "MERIDIAN_INTERNAL_TOKEN") {
			t.Fatalf("%q carries the internal token (argv %q, env %q)", s, argv, env)
		}
	}
}

func TestCommandUsesSudoForWebUser(t *testing.T) {
	argv, env := Command(testConfig(t, map[string]string{"MERIDIAN_WEB_USER": "meridian-web"}))

	want := []string{"/usr/bin/sudo", "--non-interactive", "--user=meridian-web", "/usr/bin/env", "--ignore-environment"}
	if len(argv) < 5 || !slices.Equal(argv[:5], want) {
		t.Fatalf("argv = %q, want it to start %q", argv, want)
	}
	if !slices.Equal(argv[5:len(argv)-2], env) {
		t.Fatalf("argv = %q, want the child's variables %q passed to env", argv, env)
	}
	assertNoToken(t, argv, env)
	if tail := argv[len(argv)-2:]; !slices.Equal(tail, []string{"node", "/srv/web/start.mjs"}) {
		t.Fatalf("argv ends %q, want node /srv/web/start.mjs", tail)
	}
}

func TestCommandIsNilWithoutWebDir(t *testing.T) {
	argv, _ := Command(testConfig(t, map[string]string{"MERIDIAN_WEB_DIR": ""}))
	if argv != nil {
		t.Fatalf("argv = %q, want nil", argv)
	}
}
