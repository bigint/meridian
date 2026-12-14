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

// Agent observes this server: it reports snapshots, ships logs, requests and metrics, and serves
// Meridian's live stats and log tails.
type Agent struct {
	config Config
	server proto.Config
	docker *docker.Engine
	leases *Leases
}

// New makes the agent. The link to Meridian carries the live line, and leases is this side of it.
func New(config Config, server proto.Config, engine *docker.Engine, leases *Leases) *Agent {
	return &Agent{
		config: config,
		server: server,
		docker: engine.WithTimeout(dockerTimeout),
		leases: leases,
	}
}

// Run works until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	slog.Info("agent starting", "machine_id", a.config.MachineID, "hostname", a.config.Hostname)

	hub := newStatsHub(a.docker)
	live := startLive(ctx, a.leases, a.docker, hub)
	shipper, collecting, err := startCollecting(ctx, a.config, a.server, a.docker)
	if err != nil {
		return fmt.Errorf("start collection: %w", err)
	}

	reporter, err := newReporter(a.config, a.server, a.docker, shipper)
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
