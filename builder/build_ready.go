package main

// A build claimed by a builder that can't finish it fails for good. Left queued, another builder
// takes it, or this one does later.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	readyTimeout = 10 * time.Second
	// plentyFree is never nearly full, however big the disk.
	plentyFree uint64 = 5 << 30
)

var errDiskFull = errors.New("the disk is nearly full")

// ready is nil when a build claimed now could be built and pushed, else what is in its way.
func ready(ctx context.Context, registry *Registry, config *Config) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := runBuildctl(ctx, config, "debug", "workers"); err != nil {
		return fmt.Errorf("BuildKit doesn't answer: %w", err)
	}
	if err := registry.Answers(ctx); err != nil {
		return fmt.Errorf("the registry doesn't answer: %w", err)
	}
	// Where builds are unpacked and exported, and where the registry keeps its images.
	for _, path := range []string{os.TempDir(), config.RegistryLock} {
		var disk unix.Statfs_t
		if err := unix.Statfs(path, &disk); err != nil {
			return fmt.Errorf("reading the free space at %s: %w", path, err)
		}
		block := uint64(disk.Bsize)
		if nearlyFull(disk.Blocks*block, disk.Bavail*block) {
			return fmt.Errorf("%w at %s", errDiskFull, path)
		}
	}
	return nil
}

func nearlyFull(total, free uint64) bool {
	return free < min(total/10, plentyFree)
}

// clearCache deletes BuildKit's unused cache: it clears its own only after a build.
func clearCache(ctx context.Context, config *Config) error {
	return runBuildctl(ctx, config, "prune")
}

// runBuildctl runs a buildctl command: its error holds the last line it wrote.
func runBuildctl(ctx context.Context, config *Config, args ...string) error {
	command := exec.CommandContext(ctx, "buildctl", args...)
	command.Env = stepEnv(&Step{}, config.BuildkitHost)
	command.WaitDelay = outputGrace
	output, err := command.CombinedOutput()
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return fmt.Errorf("%w: %s", err, lines[len(lines)-1])
}

func (r *Registry) Answers(ctx context.Context) error {
	response, err := r.Send(ctx, http.MethodGet, r.Base)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return statusError(http.MethodGet, r.Base, response)
	}
	return response.Body.Close()
}
