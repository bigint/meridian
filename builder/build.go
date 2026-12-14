package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// claimEvery is how often the builder asks for a build while it has none to start.
const claimEvery = 3 * time.Second

// errCancelled ends a step, a download or a push that was cancelled.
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
	// Meridian decides how many run at once: it hands out a build only while there is room.
	var builds sync.WaitGroup
	ended := &endedBuilds{wake: make(chan struct{}, 1)}
	running := map[uuid.UUID]bool{}
	pruneAt := time.Now().Add(pruneFirst)
loop:
	for {
		for _, id := range ended.take() {
			delete(running, id)
		}
		job, err := api.Claim(shutdown, sortedIDs(running))
		if shutdown.Err() != nil {
			break
		}
		switch {
		case err != nil:
			slog.Warn(err.Error())
		case job != nil:
			running[job.ID] = true
			builds.Go(func() {
				// A panic ends this build only; its id stays in the running set.
				defer func() {
					if p := recover(); p != nil {
						slog.Warn(fmt.Sprintf("a build's task ended: panicked: %v", p))
					}
				}()
				if err := runJob(shutdown, api, registry, &config, *job); err != nil {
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

// sortedIDs is the running builds' ids in a fixed order.
func sortedIDs(running map[uuid.UUID]bool) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(running))
	for id := range running {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
	return ids
}
