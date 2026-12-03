package build

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// fakeMeridian serves one build job and records what the builder sends.
type fakeMeridian struct {
	mu        sync.Mutex
	job       *nodeapi.BuildJob
	source    []byte
	cancelled bool // /log answers 409
	log       bytes.Buffer
	logPosts  int
	finished  *nodeapi.BuildResult
	badAuth   bool
}

func (m *fakeMeridian) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				m.mu.Lock()
				m.badAuth = true
				m.mu.Unlock()
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("POST /agent/builds/claim", auth(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.job == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(m.job)
		m.job = nil
	}))
	mux.HandleFunc("GET /agent/builds/42/source", auth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(m.source)
	}))
	mux.HandleFunc("POST /agent/builds/42/log", auth(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if len(b) > MaxLogPost {
			t.Errorf("log post of %d bytes", len(b))
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.logPosts++
		if m.cancelled {
			w.WriteHeader(http.StatusConflict)
			return
		}
		m.log.Write(b)
	}))
	mux.HandleFunc("POST /agent/builds/42/finish", auth(func(w http.ResponseWriter, r *http.Request) {
		var res nodeapi.BuildResult
		if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
			t.Errorf("finish body: %v", err)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.finished = &res
	}))
	return mux
}

func (m *fakeMeridian) logText() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.log.String()
}

// fakeBin puts scripts named for railpack and buildctl first on PATH.
func fakeBin(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func newBuilder(t *testing.T, m *fakeMeridian) (*Builder, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(m.handler(t))
	t.Cleanup(srv.Close)
	out := &bytes.Buffer{}
	return &Builder{
		URL:      srv.URL,
		Token:    "tok",
		Client:   srv.Client(),
		Env:      []string{"PATH=" + os.Getenv("PATH"), "BUILDKIT_HOST=tcp://127.0.0.1:1234"},
		WorkDir:  t.TempDir(),
		Out:      out,
		LogEvery: 50 * time.Millisecond,
	}, out
}

func job() *nodeapi.BuildJob {
	return &nodeapi.BuildJob{ID: 42, Repo: "acme/hello", Commit: "abc123", Image: "10.210.0.2:5000/1-5:d42"}
}

func helloSource(t *testing.T) []byte {
	return tarball(t,
		entry{name: "acme-hello-abc123/", typ: tar.TypeDir},
		entry{name: "acme-hello-abc123/package.json", body: `{"name":"hello"}`},
	).Bytes()
}

// buildctl writes the digest where --metadata-file says, as BuildKit does.
const fakeBuildctl = `echo "buildctl $1 for $BUILDKIT_HOST"
[ -z "$MERIDIAN_TOKEN" ] || echo "token leaked"
while [ $# -gt 0 ]; do
  if [ "$1" = "--metadata-file" ]; then
    printf '{"containerimage.digest":"sha256:feed"}' > "$2"
  fi
  shift
done
`

func TestBuildPushesAndFinishes(t *testing.T) {
	fakeBin(t, map[string]string{
		"railpack": `echo "railpack $1"; while [ $# -gt 0 ]; do [ "$1" = "--plan-out" ] && echo '{}' > "$2"; shift; done`,
		"buildctl": fakeBuildctl,
	})
	t.Setenv("MERIDIAN_TOKEN", "tok")
	m := &fakeMeridian{job: job(), source: helloSource(t)}
	b, out := newBuilder(t, m)
	claimed, err := b.Once(context.Background())
	if err != nil || !claimed {
		t.Fatalf("Once = %v, %v\n%s", claimed, err, out)
	}
	if m.badAuth {
		t.Fatal("a request without the token")
	}
	if m.finished == nil || m.finished.Digest != "sha256:feed" || m.finished.Error != "" {
		t.Fatalf("finished = %+v\nlog:\n%s", m.finished, m.logText())
	}
	log := m.logText()
	for _, want := range []string{"railpack prepare", "buildctl build for tcp://127.0.0.1:1234", "$ buildctl build --frontend gateway.v0"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "token leaked") || strings.Contains(log, "tok\n") {
		t.Errorf("the token reached the build:\n%s", log)
	}
	entries, _ := os.ReadDir(b.WorkDir)
	if len(entries) != 0 {
		t.Errorf("work directory left behind: %v", entries)
	}

	claimed, err = b.Once(context.Background())
	if err != nil || claimed {
		t.Fatalf("second Once = %v, %v; want nothing to claim", claimed, err)
	}
}

func TestBuildMissingRootFails(t *testing.T) {
	fakeBin(t, map[string]string{"buildctl": "echo ran; exit 1", "railpack": "echo ran; exit 1"})
	j := job()
	j.RootDir = "api"
	m := &fakeMeridian{job: j, source: helloSource(t)}
	b, _ := newBuilder(t, m)
	if _, err := b.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := `root directory "api" isn't in the repository`
	if m.finished == nil || m.finished.Error != want {
		t.Fatalf("finished = %+v, want error %q", m.finished, want)
	}
	if log := m.logText(); !strings.Contains(log, want) || strings.Contains(log, "ran") {
		t.Errorf("log:\n%s", log)
	}
}

func TestBuildCancelStopsBuildctl(t *testing.T) {
	dir := fakeBin(t, nil)
	child := filepath.Join(dir, "child.pid")
	// buildctl starts a child, as BuildKit's client does work in, and waits.
	if err := os.WriteFile(filepath.Join(dir, "buildctl"), []byte("#!/bin/sh\necho building\nsleep 30 &\necho $! > "+child+"\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &fakeMeridian{job: job(), source: tarball(t,
		entry{name: "top/Dockerfile", body: "FROM scratch\n"},
	).Bytes()}
	b, out := newBuilder(t, m)

	done := make(chan error, 1)
	go func() {
		_, err := b.Once(context.Background())
		done <- err
	}()
	var pid int
	deadline := time.Now().Add(5 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		if raw, err := os.ReadFile(child); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatalf("buildctl didn't start\n%s", out)
	}

	m.mu.Lock()
	m.cancelled = true
	m.mu.Unlock()
	start := time.Now()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Once = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the build didn't stop within 2s of the 409")
	}
	for time.Since(start) < 2*time.Second {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("buildctl's child %d is still running", pid)
	}
	if m.finished != nil {
		t.Errorf("a cancelled build sent finish %+v", m.finished)
	}
	if !strings.Contains(out.String(), "cancelled") {
		t.Errorf("kaji build didn't say it was cancelled:\n%s", out)
	}
}
