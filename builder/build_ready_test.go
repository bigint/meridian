package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBuildctl puts a buildctl on PATH that answers with script.
func fakeBuildctl(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "buildctl"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// claims is how many times a builder asked for a build in its first moments.
func claims(t *testing.T, registry string) int64 {
	t.Helper()
	var asked atomic.Int64
	api, _ := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	config := Config{BuildkitHost: "unix:///buildkitd.sock", Registry: registry, RegistryLock: testLock(t)}
	registryAt, err := newRegistry(registry, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := serve(ctx, api, registryAt, &config); err != nil {
		t.Fatal(err)
	}
	return asked.Load()
}

func TestClaimsOnlyWhenABuildCouldFinish(t *testing.T) {
	_, registry := testRegistry(t)
	healthy := registry.Base.Host
	for name, builder := range map[string]struct {
		buildctl string
		registry string
		claims   bool
	}{
		"healthy":       {`[ "$1 $2 $BUILDKIT_HOST" = "debug workers unix:///buildkitd.sock" ]`, healthy, true},
		"BuildKit down": {`echo "dial unix: connection refused" >&2; exit 1`, healthy, false},
		"registry down": {"exit 0", "127.0.0.1:1", false},
	} {
		t.Run(name, func(t *testing.T) {
			fakeBuildctl(t, builder.buildctl)
			if got := claims(t, builder.registry); (got > 0) != builder.claims {
				t.Errorf("asked for a build %d times", got)
			}
		})
	}
}

func TestReadySaysWhy(t *testing.T) {
	_, registry := testRegistry(t)
	fakeBuildctl(t, `echo "dial unix: connection refused" >&2; exit 1`)
	err := ready(context.Background(), registry, &Config{RegistryLock: testLock(t)})
	if err == nil || !strings.Contains(err.Error(), "BuildKit") || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("got %v, want what BuildKit said", err)
	}
}

func TestNearlyFull(t *testing.T) {
	const gib = 1 << 30
	for _, disk := range []struct {
		total, free uint64
		full        bool
	}{
		{10 * gib, 2 * gib, false},
		{10 * gib, gib / 2, true},
		{40 * gib, 5 * gib, false},
		{40 * gib, 3 * gib, true},
		// A big disk has room while under a tenth of it is free.
		{1000 * gib, 20 * gib, false},
		{1000 * gib, 4 * gib, true},
	} {
		if got := nearlyFull(disk.total, disk.free); got != disk.full {
			t.Errorf("%d of %d GiB free: got %v", disk.free/gib, disk.total/gib, got)
		}
	}
}
