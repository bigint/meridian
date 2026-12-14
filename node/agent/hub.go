package agent

// Stats streams stay open only while someone watches; history takes its own one-shot samples.

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	reconcileEvery = 5 * time.Second
	// So a stalled container never shows frozen numbers.
	staleAfter = 5 * time.Second
	// Containers streamed at once.
	maxLiveContainers = 500
)

// statsStreams are the samples of each container streamed, by id. A published map is never changed.
type statsStreams map[string]*liveSamples

// statsHub streams the running containers' stats while it has users.
type statsHub struct {
	Docker *docker.Engine
	// Never held across a call to Docker.
	Mu    sync.Mutex
	Count int
	// Ends the open window, and every stats stream with it; nil when the hub is closed.
	Window context.CancelFunc
	// The window Streams was published for.
	WindowCtx context.Context
	Streams   statsStreams
}

// hubLease keeps the hub open until Release.
type hubLease struct {
	Hub      *statsHub
	Released bool
}

func newStatsHub(engine *docker.Engine) *statsHub {
	return &statsHub{Docker: engine, Streams: statsStreams{}}
}

func (h *statsHub) Acquire() *hubLease {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	h.Count++
	if h.Window == nil {
		window, cancel := context.WithCancel(context.Background())
		h.Window = cancel
		h.WindowCtx = window
		go reconcileLoop(window, h)
	}
	return &hubLease{Hub: h}
}

func (h *statsHub) CurrentStreams() statsStreams {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	return h.Streams
}

// Publish is skipped if window has ended meanwhile: the hub is closed, or open for a newer window.
func (h *statsHub) Publish(window context.Context, streams statsStreams) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if window.Err() == nil {
		h.Streams = streams
	}
}

// Release is the user leaving; the last one closes the hub.
func (l *hubLease) Release() {
	if l.Released {
		return
	}
	l.Released = true
	h := l.Hub
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if h.Count > 0 {
		h.Count--
	}
	if h.Count == 0 && h.Window != nil {
		// And every stats stream with it.
		h.Window()
		h.Window = nil
		h.WindowCtx = nil
		h.Streams = statsStreams{}
	}
}

// samples are a container's last two stats readings.
type samples struct {
	Prev *docker.Counters
	Cur  *docker.Counters
	// Zero until the first reading.
	Arrived time.Time
}

// liveSamples are samples that the stream writes and the sampler reads.
type liveSamples struct {
	Mu      sync.Mutex
	Samples samples
}

func (s *liveSamples) Push(counters docker.Counters) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.Samples.Prev = s.Samples.Cur
	s.Samples.Cur = &counters
	s.Samples.Arrived = time.Now()
}

// Frame is the container's live stats; none until two fresh readings.
func (s *liveSamples) Frame(id string, now time.Time) (proto.ContainerStats, bool) {
	s.Mu.Lock()
	rates, ok := s.Samples.Rates(now)
	s.Mu.Unlock()
	if !ok {
		return proto.ContainerStats{}, false
	}
	return rates.Frame(id), true
}

func (s samples) Fresh(now time.Time) bool {
	return !s.Arrived.IsZero() && max(now.Sub(s.Arrived), 0) <= staleAfter
}

// Rates are the rates between the last two readings, while fresh.
func (s samples) Rates(now time.Time) (docker.Rates, bool) {
	if s.Prev == nil || s.Cur == nil || !s.Fresh(now) {
		return docker.Rates{}, false
	}
	return s.Cur.Since(*s.Prev)
}

// statsStream is one container's stats stream.
type statsStream struct {
	Stop context.CancelFunc
	// Closed when the stream has ended; Err is how.
	Done    chan struct{}
	Err     error
	Samples *liveSamples
}

func (s *statsStream) Finished() bool {
	select {
	case <-s.Done:
		return true
	default:
		return false
	}
}

func reconcileLoop(window context.Context, hub *statsHub) {
	streams := map[string]*statsStream{}
	ticker := time.NewTicker(reconcileEvery)
	defer ticker.Stop()
	for {
		if window.Err() != nil {
			return
		}
		reconcileStreams(window, hub.Docker, streams)
		published := make(statsStreams, len(streams))
		for id, stream := range streams {
			published[id] = stream.Samples
		}
		hub.Publish(window, published)
		select {
		case <-window.Done():
			return
		case <-ticker.C:
		}
	}
}

func reconcileStreams(window context.Context, engine *docker.Engine, streams map[string]*statsStream) {
	listed, err := engine.ListAll(window)
	if window.Err() != nil {
		return
	}
	if err != nil {
		slog.Warn("stats: cannot list containers", "error", err.Error())
		return
	}
	want := liveIDs(listed)

	failed := 0
	firstError := ""
	for id, stream := range streams {
		_, wanted := want[id]
		if wanted && !stream.Finished() {
			continue
		}
		// A wanted one is restarted just below.
		delete(streams, id)
		stream.Stop()
		if wanted && stream.Err != nil && !docker.IsNotFound(stream.Err) {
			failed++
			if firstError == "" {
				firstError = stream.Err.Error()
			}
		}
	}
	for id := range want {
		if _, ok := streams[id]; !ok {
			streams[id] = startStream(window, engine, id)
		}
	}
	if firstError != "" {
		slog.Warn("stats: streams ended early and are being restarted",
			"streams", failed,
			"first_error", firstError)
	}
}

func liveIDs(listed []docker.Summary) map[string]struct{} {
	var ids []string
	for _, container := range listed {
		if container.State != docker.StateRunning {
			continue
		}
		if _, ok := classify(container.Labels); ok {
			ids = append(ids, container.ID)
		}
	}
	slices.Sort(ids)
	if len(ids) > maxLiveContainers {
		ids = ids[:maxLiveContainers]
	}
	want := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	return want
}

func startStream(window context.Context, engine *docker.Engine, id string) *statsStream {
	ctx, cancel := context.WithCancel(window)
	stream := &statsStream{
		Stop:    cancel,
		Done:    make(chan struct{}),
		Samples: &liveSamples{},
	}
	go func() {
		defer close(stream.Done)
		// It returns once the container stops.
		stream.Err = engine.Stats(ctx, id, stream.Samples.Push)
	}()
	return stream
}
