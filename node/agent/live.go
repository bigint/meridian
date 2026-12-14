package agent

// The agent's live line: stats and log tails while someone watches. The link to Meridian carries
// it; this side samples and tails, and hands what it has to the link's end.

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/bigint/meridian/node/docker"
)

// Past these, leases are dropped; the next renewal does the job.
const (
	watchesWaiting = 8
	tailsWaiting   = 32
	framesWaiting  = 64
)

// TailRequest is Meridian asking for a container's logs for Seconds, starting with its last Backlog
// lines.
type TailRequest struct {
	Container string
	Seconds   uint32
	Backlog   uint32
}

// LineEnd is the link's end of the live line.
type LineEnd struct {
	// Whether Meridian took the hello; frames wait for it.
	Ready *atomic.Bool
	// Encoded, ready to send.
	Frames  <-chan string
	Watches chan<- uint32
	Tails   chan<- TailRequest
}

// Leases are the sampler's and tailer's end.
type Leases struct {
	outbox  *outbox
	watches <-chan uint32
	tails   <-chan TailRequest
}

// Line makes the live line between the link to Meridian and the agent.
func Line() (*LineEnd, *Leases) {
	ready := &atomic.Bool{}
	frames := make(chan string, framesWaiting)
	watches := make(chan uint32, watchesWaiting)
	tails := make(chan TailRequest, tailsWaiting)
	end := &LineEnd{
		Ready:   ready,
		Frames:  frames,
		Watches: watches,
		Tails:   tails,
	}
	leases := &Leases{
		outbox:  newOutbox(ready, frames),
		watches: watches,
		tails:   tails,
	}
	return end, leases
}

// startLive runs the sampler and the tailer; the channel closes once both have stopped.
func startLive(ctx context.Context, leases *Leases, engine *docker.Engine, hub *statsHub) <-chan struct{} {
	sampler := newSampler(hub, leases.outbox)
	tailer := newTailer(engine, leases.outbox)
	done := make(chan struct{})
	go func() {
		var both sync.WaitGroup
		both.Go(func() { sampler.Run(ctx, leases.watches) })
		both.Go(func() { tailer.Run(ctx, leases.tails) })
		both.Wait()
		close(done)
	}()
	return done
}
