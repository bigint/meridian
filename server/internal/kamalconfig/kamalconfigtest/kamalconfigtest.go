// Package kamalconfigtest runs the real parser for tests in other packages.
package kamalconfigtest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bigint/meridian/server/internal/kamalconfig"
)

const install = `Install Ruby (on macOS: brew install ruby, with /opt/homebrew/bin first on PATH), ` +
	`then the parser's gems: cd parser && BUNDLE_GEMFILE=$PWD/Gemfile BUNDLE_LOCKFILE=$PWD/Gemfile.lock bundle install`

// Good returns a small config that parses, for the given service.
func Good(service string) string {
	return "service: " + service + "\n" +
		"image: example/" + service + "\n" +
		"servers: [ web-9.example.com ]\n" +
		"registry:\n" +
		"  server: ghcr.io\n" +
		"  username: example\n" +
		"  password:\n" +
		"    - KAMAL_REGISTRY_PASSWORD\n" +
		"builder:\n" +
		"  arch: amd64\n"
}

// Dir is the repository's parser/ directory, absolute.
func Dir(t testing.TB) string {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("kamalconfigtest: cannot locate source file")
	}
	// server/internal/kamalconfig/kamalconfigtest/kamalconfigtest.go
	return filepath.Join(filepath.Dir(here), "..", "..", "..", "..", "parser")
}

var (
	probeOnce sync.Once
	probeErr  error
)

// Runner returns the real parser, run as this user with this process's
// environment for the passthrough variables. It fails the test, never skips
// it, when ruby or the parser's gems are missing.
func Runner(t testing.TB) *kamalconfig.Runner {
	t.Helper()
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Fatalf("ruby isn't on PATH, and the parser needs it. %s", install)
	}
	if ruby, err = filepath.Abs(ruby); err != nil {
		t.Fatal(err)
	}
	r := &kamalconfig.Runner{Dir: Dir(t), Ruby: ruby, Getenv: os.Getenv}

	probeOnce.Do(func() {
		_, probeErr = r.Parse(context.Background(),
			map[string]string{"config/deploy.yml": Good("probe")},
			[]kamalconfig.Entry{{Path: "config/deploy.yml"}})
	})
	if probeErr != nil {
		t.Fatalf("the parser doesn't run with %s: %v. %s", ruby, probeErr, install)
	}
	return r
}

// CachedRunner is the real parser, remembering what it parsed.
type CachedRunner struct {
	runner *kamalconfig.Runner
	calls  atomic.Int64
}

var (
	cacheMu sync.Mutex
	cache   = map[[sha256.Size]byte][]byte{}
)

// Cached returns the real parser, remembering results by files and entries
// for the test binary's life. Each parse takes about half a second and most
// tests parse the same files. Failures are not kept.
func Cached(t testing.TB) *CachedRunner {
	t.Helper()
	return &CachedRunner{runner: Runner(t)}
}

// Parse is kamalconfig.Runner.Parse, answered from the cache when these files
// and entries were parsed before. Every caller gets its own copy.
func (c *CachedRunner) Parse(ctx context.Context, files map[string]string, entries []kamalconfig.Entry) ([]kamalconfig.Result, error) {
	c.calls.Add(1)
	request, err := json.Marshal(struct {
		Files   map[string]string   `json:"files"`
		Entries []kamalconfig.Entry `json:"entries"`
	}{files, entries})
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256(request)

	cacheMu.Lock()
	kept, ok := cache[key]
	cacheMu.Unlock()
	if !ok {
		results, err := c.runner.Parse(ctx, files, entries)
		if err != nil {
			return nil, err
		}
		if kept, err = json.Marshal(results); err != nil {
			return nil, err
		}
		cacheMu.Lock()
		cache[key] = kept
		cacheMu.Unlock()
	}

	var results []kamalconfig.Result
	if err := json.Unmarshal(kept, &results); err != nil {
		return nil, err
	}
	return results, nil
}

// Calls is the number of parses asked of this CachedRunner, cached or not.
func (c *CachedRunner) Calls() int { return int(c.calls.Load()) }
