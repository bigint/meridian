package main

// The leader's periodic jobs. Each runs at once when this replica takes the lead: that is safe, as
// silences and waits count from when it took the lead, not earlier.

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/bigint/meridian/server/api"
	"github.com/bigint/meridian/server/builds"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/desired"
	"github.com/bigint/meridian/server/github"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
)

const (
	sessionsEvery  = time.Hour
	trimEvery      = time.Hour
	redeliverAfter = time.Minute
	notifyEvery    = 5 * time.Second
	alertsEvery    = time.Minute
)

func spawnScheduler(s *api.AppState, t *tasks.Tasks) {
	group := t.Group("scheduler")

	every(group, "delete expired sessions", sessionsEvery, func(ctx context.Context) {
		count, err := s.Auth.DeleteExpiredSessions(ctx)
		switch {
		case err != nil:
			slog.Error("delete expired sessions", "error", err.Error())
		case count > 0:
			slog.Info("deleted expired sessions", "count", count)
		}
		count, err = s.Auth.DeleteExpiredLinks(ctx)
		switch {
		case err != nil:
			slog.Error("delete expired links", "error", err.Error())
		case count > 0:
			slog.Info("deleted expired links", "count", count)
		}
	})

	every(group, "trim history", trimEvery, func(ctx context.Context) {
		count, err := deploy.Trim(ctx, s.Store)
		switch {
		case err != nil:
			slog.Warn("trim old deployments", "error", err.Error())
		case count > 0:
			slog.Info("trimmed old deployments", "count", count)
		}
	})

	// A minute in, so Meridian is listening when GitHub sends them.
	everyAfter(group, "redeliver missed pushes", redeliverAfter, github.RedeliverEvery,
		func(ctx context.Context) { redeliver(ctx, s) })

	// Silences count from when this replica took the lead too: while Postgres was out of reach,
	// or another replica led, nodes spoke to replicas that couldn't write it down. The runs of
	// one job never overlap, so led needs no lock.
	var led *presence.Started
	every(group, "settle deployments", desired.SweepEvery, func(ctx context.Context) {
		if led == nil {
			started, err := presence.StartedNow(ctx, s.Store.Read())
			if err != nil {
				slog.Warn("settle deployments", "error", err.Error())
				return
			}
			led = &started
		}
		moved, err := desired.Sweep(ctx, s.Store, store.Now(), *led)
		switch {
		case err != nil:
			slog.Warn("settle deployments", "error", err.Error())
		case moved:
			// The feed tells the pages: deployments are in it.
			s.Cloudflare.Kick()
		}
	})

	every(group, "email finished deployments", notifyEvery, func(ctx context.Context) {
		if _, err := notify.Deployments(ctx, s.Store, s.Vault, &s.Config.URL, store.Now()); err != nil {
			slog.Warn("email finished deployments", "error", err.Error())
		}
	})

	every(group, "email Owners' alerts", alertsEvery, func(ctx context.Context) {
		if err := s.Notifier().AlertOwners(ctx); err != nil {
			slog.Warn("email Owners' alerts", "error", err.Error())
		}
	})

	sweepBuilds(s, group)
}

func sweepBuilds(s *api.AppState, group *tasks.Group) {
	// Its builder may have kept building while Meridian was down.
	up := s.Started.At
	sweep := func(ctx context.Context) {
		count, err := builds.FailQuiet(ctx, s.Store, up, store.Now())
		switch {
		case err != nil:
			slog.Warn("fail quiet builds", "error", err.Error())
		case count > 0:
			slog.Info("failed quiet builds", "count", count)
		}
	}
	ctx := group.Context()
	group.Go(func() {
		// Requeue builds claimed before a restart before the sweep can fail them.
		count, err := builds.RequeueStale(ctx, s.Store, store.Now())
		switch {
		case err != nil:
			slog.Error("requeue stale builds", "error", err.Error())
		case count > 0:
			slog.Info("requeued stale builds", "count", count)
		}
		repeat(ctx, "fail quiet builds", builds.SweepEvery, sweep)
	})
}

func redeliver(ctx context.Context, s *api.AppState) {
	count, err := github.RedeliverMissed(ctx, githubHandler(s))
	switch {
	case err != nil:
		slog.Warn("redeliver missed pushes", "error", err.Error())
	case count > 0:
		slog.Info("asked GitHub to send missed deliveries again", "count", count)
	}
}

// every runs job now and then every period, until the group stops.
func every(group *tasks.Group, name string, period time.Duration, job func(ctx context.Context)) {
	ctx := group.Context()
	group.Go(func() { repeat(ctx, name, period, job) })
}

// everyAfter is every, starting after delay.
func everyAfter(group *tasks.Group, name string, delay, period time.Duration, job func(ctx context.Context)) {
	ctx := group.Context()
	group.Go(func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			repeat(ctx, name, period, job)
		}
	})
}

// repeat runs job now and then every period until ctx ends. A slow run delays the next. Each run
// is its own goroutine, so a panic ends only that run, not the server.
func repeat(ctx context.Context, name string, period time.Duration, job func(ctx context.Context)) {
	next := time.Now()
	for {
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		next = time.Now().Add(period)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() {
				if recovered := recover(); recovered != nil {
					slog.Error("panicked", "panic", fmt.Sprintf("%v\n%s", recovered, debug.Stack()))
					slog.Error("scheduled task panicked", "task", name)
				}
			}()
			job(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-done:
		}
	}
}
