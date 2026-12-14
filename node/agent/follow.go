package agent

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/node/docker"
)

const (
	followEvery = 5 * time.Second
	// So lines read late still find a gone container's target.
	goneTargetTTL = time.Hour
)

// goneTarget is a gone container's target, and when it went.
type goneTarget struct {
	Target requestTarget
	At     time.Time
}

type follower struct {
	Docker     *docker.Engine
	Shipper    *shipper
	Positions  *positions
	Targets    *atomic.Pointer[requestTargets]
	Gone       map[string]goneTarget
	Followed   map[string]*followed
	ListWarned bool
}

func newFollower(engine *docker.Engine, shipper *shipper, positions *positions) *follower {
	targets := &atomic.Pointer[requestTargets]{}
	targets.Store(&requestTargets{})
	return &follower{
		Docker:    engine,
		Shipper:   shipper,
		Positions: positions,
		Targets:   targets,
		Gone:      map[string]goneTarget{},
		Followed:  map[string]*followed{},
	}
}

// Run follows until stop. Rows queued when a run stops are emptied with the shipper's queues, so
// the next run starts from the saved positions.
func (f *follower) Run(stop context.Context) {
	var streams sync.WaitGroup
	ticker := time.NewTicker(followEvery)
	defer ticker.Stop()
	for stop.Err() == nil {
		f.reconcile(stop, &streams)
		select {
		case <-stop.Done():
		case <-ticker.C:
		}
	}
	streams.Wait()
	// Every stream has stopped, so lines that shipped nothing can still move the positions.
	for id, followed := range f.Followed {
		commit(f.Positions, id, followed.Marks)
	}
}

func (f *follower) reconcile(stop context.Context, streams *sync.WaitGroup) {
	listed, err := f.Docker.ListAll(stop)
	if stop.Err() != nil {
		return
	}
	if err != nil {
		if !f.ListWarned {
			slog.Warn("collect logs: cannot list containers", "error", err.Error())
			f.ListWarned = true
		}
		return
	}
	f.ListWarned = false
	f.publishTargets(listed)

	seen := make(map[string]struct{}, len(listed))
	for _, container := range listed {
		seen[container.ID] = struct{}{}
	}
	now := time.Now()
	for _, container := range listed {
		f.look(container, now, stop, streams)
	}
	f.forgetGone(seen)
}

func (f *follower) look(container docker.Summary, now time.Time, stop context.Context, streams *sync.WaitGroup) {
	source, ok := sourceOf(container.Labels)
	if !ok {
		return
	}
	one, ok := f.Followed[container.ID]
	if !ok {
		one = &followed{Source: source, Marks: &sharedMarks{}}
		f.Followed[container.ID] = one
	}
	commit(f.Positions, container.ID, one.Marks)
	state, ok := settle(&one.Stream)
	if !ok {
		return
	}
	running := container.State == docker.StateRunning
	if running {
		state.Drained = false
	}
	if state.RetryAt != nil && now.Before(*state.RetryAt) {
		return
	}
	// Read a stopped container to its end once (it may have run between looks); one never started
	// has no lines.
	if !running && (state.Drained || container.State == docker.StateCreated || container.State == docker.StateRemoving) {
		return
	}
	taken := *state
	*state = streamState{}
	cx := streamContext{
		Docker:    f.Docker,
		Shipper:   f.Shipper,
		Positions: f.Positions,
		Targets:   f.Targets,
		Stop:      stop,
	}
	task := &followTask{Done: make(chan struct{})}
	id, source, marks := container.ID, one.Source, one.Marks
	streams.Go(func() {
		defer close(task.Done)
		task.State = follow(cx, id, source, marks, taken)
	})
	one.Stream.Running = task
}

func (f *follower) forgetGone(seen map[string]struct{}) {
	for id, followed := range f.Followed {
		_, listed := seen[id]
		if !listed && followed.Stream.Running == nil {
			delete(f.Followed, id)
		}
	}
	var gone []string
	for _, id := range f.Positions.Containers() {
		_, listed := seen[id]
		_, followed := f.Followed[id]
		if !listed && !followed {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		f.Positions.Forget(gone)
	}
}

func (f *follower) publishTargets(listed []docker.Summary) {
	now := time.Now()
	targets := make(requestTargets, len(listed))
	for _, container := range listed {
		targets[docker.Short(container.ID)] = requestTarget{
			ID:  container.ID,
			IDs: labelIDs(container.Labels),
		}
	}
	for key, target := range *f.Targets.Load() {
		_, listed := targets[key]
		_, gone := f.Gone[key]
		if !listed && !gone {
			f.Gone[key] = goneTarget{Target: target, At: now}
		}
	}
	for key, gone := range f.Gone {
		_, back := targets[key]
		if back || now.Sub(gone.At) > goneTargetTTL {
			delete(f.Gone, key)
		}
	}
	for key, gone := range f.Gone {
		targets[key] = gone.Target
	}
	f.Targets.Store(&targets)
}
