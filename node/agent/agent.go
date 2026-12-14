package agent

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	liveGoodbye = 2 * time.Second
	// Bounds a call to Docker, and the start of a stream.
	dockerTimeout = 10 * time.Second
)

// Run observes this server until ctx ends: it reports snapshots, ships logs, requests and
// metrics, and serves Meridian's live stats and log tails. The link to Meridian carries the live
// line, and leases is this side of it.
func Run(ctx context.Context, config Config, server proto.Config, engine *docker.Engine, leases *Leases) error {
	slog.Info("agent starting", "machine_id", config.MachineID, "hostname", config.Hostname)
	engine = engine.WithTimeout(dockerTimeout)

	hub := newStatsHub(engine)
	live := startLive(ctx, leases, engine, hub)
	shipper, collecting, err := startCollecting(ctx, config, server, engine)
	if err != nil {
		return fmt.Errorf("start collection: %w", err)
	}

	reporter, err := newReporter(config, server, engine, shipper)
	if err != nil {
		return fmt.Errorf("build the HTTP client: %w", err)
	}
	reporter.Run(ctx)

	// Let the sampler and tails stop, but never hold up shutdown.
	goodbye := time.NewTimer(liveGoodbye)
	defer goodbye.Stop()
	select {
	case <-live:
	case <-goodbye.C:
	}
	// Saves the shipped positions.
	<-collecting
	slog.Info("agent stopped")
	return nil
}
