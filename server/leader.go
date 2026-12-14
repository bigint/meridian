package main

// Work that must run once however many replicas serve: the one holding a Postgres advisory lock
// runs it. A replica that dies or loses its connection lets go, and another takes it.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/bigint/meridian/server/acme"
	"github.com/bigint/meridian/server/api"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
)

const (
	// leadKey is the advisory lock's key: "merilead" in ASCII.
	leadKey int64 = 0x6d65_7269_6c65_6164
	// How often a replica without the lead asks for it, and the leader checks it still has it.
	leadEvery = 5 * time.Second
	// How long the background work may take to stop when the lead is lost.
	leadStopWithin = 30 * time.Second
)

func spawnLeader(s *api.AppState, t *tasks.Tasks) {
	group := t.Group("leader")
	ctx := group.Context()
	group.Go(func() { seekLead(ctx, s, t) })
}

// seekLead asks for the lead until ctx ends, and runs the background work while it holds it.
func seekLead(ctx context.Context, s *api.AppState, t *tasks.Tasks) {
	said := false
	for {
		held, err := s.Store.TryLead(ctx, leadKey)
		if ctx.Err() != nil {
			if held != nil {
				held.Release(context.Background())
			}
			return
		}
		switch {
		case err != nil:
			if !said {
				slog.Warn("leader: couldn't ask for the lead", "error", err.Error())
				said = true
			}
		case held != nil:
			said = false
			if !lead(ctx, s, held, t) {
				return
			}
		}
		if !hub.Sleep(ctx, leadEvery) {
			return
		}
	}
}

// lead runs the background work until the lead is lost or ctx ends, and is false when ctx ended.
func lead(ctx context.Context, s *api.AppState, held *store.Held, t *tasks.Tasks) bool {
	slog.Info("leader: this replica runs the background work")
	jobs := t.Sub()
	spawnScheduler(s, jobs)
	acme.Spawn(&acme.Issuer{
		Store:     s.Store,
		Vault:     s.Vault,
		Directory: s.Config.ACMEDirectory,
		Pointed:   acme.PointedClient(),
		Site:      &s.Config.URL,
	}, jobs)
	defer func() {
		jobs.Shutdown(time.Now().Add(leadStopWithin))
		held.Release(context.Background())
	}()
	for hub.Sleep(ctx, leadEvery) {
		// Unanswered, Postgres may already have let go: another replica could be leading.
		checkCtx, cancel := context.WithTimeout(context.Background(), leadEvery)
		err := held.Check(checkCtx)
		late := errors.Is(checkCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err == nil {
			continue
		}
		if late {
			slog.Warn("leader: Postgres didn't answer in time; giving up the lead")
		} else {
			slog.Warn("leader: lost the lead", "error", err.Error())
		}
		return true
	}
	return false
}
