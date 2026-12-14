package agent

// Everything slow happens in the tails' own goroutines, so the tailer never waits on Docker.

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/node/docker"
)

const sweepEvery = 1 * time.Second

type tailer struct {
	Docker *docker.Engine
	Outbox *outbox
	Active map[string]*tail
	Tasks  sync.WaitGroup
}

type tail struct {
	Lease lease
	Stop  context.CancelFunc
	// Closed when the follow has ended.
	Done chan struct{}
	// At most one history fetch runs per container.
	Fetching *atomic.Bool
	// Closed once the follow has let the container in.
	Admitted chan struct{}
	Context  tailContext
}

func (t *tail) Finished() bool {
	select {
	case <-t.Done:
		return true
	default:
		return false
	}
}

func newTailer(engine *docker.Engine, outbox *outbox) *tailer {
	return &tailer{Docker: engine, Outbox: outbox, Active: map[string]*tail{}}
}

func (t *tailer) Run(ctx context.Context, tails <-chan TailRequest) {
	sweep := time.NewTicker(sweepEvery)
	defer sweep.Stop()
	for running := true; running; {
		select {
		case <-ctx.Done():
			running = false
		case request := <-tails:
			t.Handle(ctx, request)
		case <-sweep.C:
			t.Sweep()
		}
	}
	for _, tail := range t.Active {
		tail.Stop()
	}
	t.Tasks.Wait()
}

func (t *tailer) Handle(shutdown context.Context, request TailRequest) {
	if request.Seconds == 0 {
		return
	}
	// A tail that ended or lapsed is started afresh by a new lease.
	t.Sweep()

	if tail, ok := t.Active[request.Container]; ok {
		tail.Lease.Watch(request.Seconds)
		// Already following: history is a separate one-shot read; the follow is never touched.
		if request.Backlog > 0 && !tail.Fetching.Swap(true) {
			t.Tasks.Go(func() {
				fetchBacklog(tail.Context, request.Backlog, tail.Admitted, tail.Done, tail.Fetching)
			})
		}
		return
	}

	stop, cancel := context.WithCancel(shutdown)
	tail := &tail{
		Stop:     cancel,
		Done:     make(chan struct{}),
		Fetching: &atomic.Bool{},
		Admitted: make(chan struct{}),
		Context: tailContext{
			Docker: t.Docker,
			Outbox: t.Outbox,
			ID:     request.Container,
			Stop:   stop,
		},
	}
	admit := sync.OnceFunc(func() { close(tail.Admitted) })
	t.Tasks.Go(func() {
		defer close(tail.Done)
		followTail(tail.Context, request.Backlog, admit)
	})
	tail.Lease.Watch(request.Seconds)
	t.Active[request.Container] = tail
}

func (t *tailer) Sweep() {
	for id, tail := range t.Active {
		if !tail.Finished() && tail.Lease.Live() {
			continue
		}
		tail.Stop()
		delete(t.Active, id)
	}
}
