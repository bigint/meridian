package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// claimEvery is how often the builder asks for a build while it has none to start.
const claimEvery = 3 * time.Second

var errCancelled = errors.New("cancelled")

func userAgent() string {
	return "meridian-builder/" + proto.Version()
}

type Config struct {
	Meridian     proto.Config
	BuildkitHost string
	Registry     string
	// RegistryLock: a push holds this lock shared, so the registry's garbage collector never runs
	// during one.
	RegistryLock string
}

func configFromEnv() (Config, error) {
	meridian, err := proto.ConfigFromEnv()
	if err != nil {
		return Config{}, err
	}
	buildkitHost, err := proto.Required("BUILDKIT_HOST")
	if err != nil {
		return Config{}, err
	}
	registry, err := proto.Required("MERIDIAN_REGISTRY")
	if err != nil {
		return Config{}, err
	}
	registryLock, err := proto.Required("MERIDIAN_REGISTRY_LOCK")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Meridian:     meridian,
		BuildkitHost: buildkitHost,
		Registry:     registry,
		RegistryLock: registryLock,
	}, nil
}

// endedBuilds is the builds that ended and are not yet taken off the running set. wake gets a
// signal on each.
type endedBuilds struct {
	mu   sync.Mutex
	ids  []uuid.UUID
	wake chan struct{}
}

func (e *endedBuilds) add(id uuid.UUID) {
	e.mu.Lock()
	e.ids = append(e.ids, id)
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *endedBuilds) take() []uuid.UUID {
	e.mu.Lock()
	defer e.mu.Unlock()
	ids := e.ids
	e.ids = nil
	return ids
}

// run claims builds and runs each until shutdown, then waits for the running ones to stop.
func run(shutdown context.Context, config Config) error {
	// No overall timeout: a source download may take minutes.
	api := &API{Meridian: proto.NewMeridian(config.Meridian, userAgent(), 0)}
	registry, err := newRegistry(config.Registry, userAgent())
	if err != nil {
		return fmt.Errorf("MERIDIAN_REGISTRY: %w", err)
	}
	return serve(shutdown, api, registry, &config)
}

// serve claims builds only while this builder is ready for one.
func serve(shutdown context.Context, api *API, registry *Registry, config *Config) error {
	// Meridian decides how many run at once: it hands out a build only while there is room.
	var builds sync.WaitGroup
	ended := &endedBuilds{wake: make(chan struct{}, 1)}
	running := map[uuid.UUID]bool{}
	pruneAt := time.Now().Add(pruneFirst)
	// unready is why the last round claimed nothing, "" when it was ready.
	unready := ""
loop:
	for {
		for _, id := range ended.take() {
			delete(running, id)
		}
		blocked := ready(shutdown, registry, config)
		if shutdown.Err() != nil {
			break
		}
		unready = logUnready(unready, blocked)
		var job *proto.BuildJob
		var err error
		if blocked == nil {
			job, err = api.Claim(shutdown, slices.Collect(maps.Keys(running)))
			if shutdown.Err() != nil {
				break
			}
		}
		switch {
		case err != nil:
			slog.Warn(err.Error())
		case job != nil:
			running[job.ID] = true
			builds.Go(func() {
				if err := runJob(shutdown, api, registry, config, *job); err != nil {
					slog.Warn(fmt.Sprintf("build %s: %s", job.ID, err))
				}
				ended.add(job.ID)
			})
			// There may be more queued, and room for them: ask again at once.
			continue
		case len(running) == 0 && !time.Now().Before(pruneAt):
			// The registry is cleaned only with no build in flight.
			err := prune(shutdown, api, registry)
			if shutdown.Err() != nil {
				break loop
			}
			if err != nil {
				slog.Warn(fmt.Sprintf("registry cleanup: %s", err))
			}
			if errors.Is(blocked, errDiskFull) {
				if err := clearCache(shutdown, config); err != nil && shutdown.Err() == nil {
					slog.Warn(fmt.Sprintf("BuildKit cache cleanup: %s", err))
				}
			}
			pruneAt = time.Now().Add(pruneEvery)
		}
		select {
		case <-time.After(claimEvery):
		// A build that ended frees room: ask again at once.
		case <-ended.wake:
		case <-shutdown.Done():
			break loop
		}
	}
	// Each build stops on shutdown itself.
	builds.Wait()
	return nil
}

// logUnready logs what keeps the builder from claiming once, not on every round, and when it is
// over: what to pass it next time.
func logUnready(before string, blocked error) string {
	now := ""
	if blocked != nil {
		now = blocked.Error()
	}
	switch {
	case now == before:
	case now == "":
		slog.Info("ready again: claiming builds")
	default:
		slog.Warn("not claiming builds: " + now)
	}
	return now
}
