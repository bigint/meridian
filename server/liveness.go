package main

// Says when a server goes quiet or comes back, and writes what presence heard back to Postgres.

import (
	"context"
	"log/slog"
	"time"

	"github.com/bigint/meridian/server/api"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/bigint/meridian/server/world"
)

const (
	// Postgres lags a live server by at most this plus a snapshot interval, and a restart: well
	// under presence.StaleAfter, so after a crash a live server never looks gone.
	checkpointEvery = 10 * time.Second
	judgeEvery      = time.Second
)

func spawnLiveness(s *api.AppState, t *tasks.Tasks) {
	group := t.Group("liveness")
	ctx := group.Context()
	st, live, worlds, started := s.Store, s.Live, s.World, *s.Started
	group.Go(func() { watchLiveness(ctx, st, live, worlds, started) })
}

// isLive is whether the agent and the node count as live, by the rules routes go by.
func isLive(seen presence.Seen, now time.Time, started presence.Started) (agent, node bool) {
	agent = seen.Agent != nil && !presence.StaleAt(presence.HeardSince(seen.Agent, started, presence.StaleAfter), now)
	return agent, presence.NodeHeard(seen.Node, now, started)
}

func watchLiveness(ctx context.Context, st *store.Store, live *hub.Hub, worlds *world.Worlds, started presence.Started) {
	pres := presence.Default
	if err := pres.Seed(ctx, st); err != nil {
		slog.Warn("liveness: couldn't read the servers", "error", err.Error())
	}
	judging := time.NewTicker(judgeEvery)
	defer judging.Stop()
	checkpoint := time.NewTicker(checkpointEvery)
	defer checkpoint.Stop()
	judge := func() {
		now := store.Now()
		// Routes and private names follow liveness.
		flipped := pres.Flips(func(seen presence.Seen) (bool, bool) { return isLive(seen, now, started) })
		if len(flipped) == 0 {
			return
		}
		current := worlds.Now()
		var topics []hub.Topic
		for _, id := range flipped {
			topics = append(topics, current.ServerTopics(id)...)
		}
		live.Publish(topics)
		worlds.Nudge()
	}
	judge()
	for {
		select {
		case <-ctx.Done():
			// The next start tells when this one went down from these times.
			writeBack(context.Background(), st)
			return
		case <-judging.C:
			judge()
		case <-checkpoint.C:
			writeBack(ctx, st)
			// Other replicas hear other servers: take what they wrote back.
			if err := pres.Seed(ctx, st); err != nil {
				slog.Warn("liveness: couldn't read the servers", "error", err.Error())
			}
		}
	}
}

func writeBack(ctx context.Context, st *store.Store) {
	if err := presence.Default.WriteBack(ctx, st); err != nil {
		slog.Warn("liveness: couldn't write presence back", "error", err.Error())
	}
}
