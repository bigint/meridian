package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	frameInterval     = time.Second
	reconcileInterval = 5 * time.Second
	maxLiveContainers = 500
	// A stream that has not produced a sample for this long is not reported
	// until it recovers, so a stalled container never shows frozen numbers.
	staleAfter = 5 * time.Second
)

// liveFrame is the data of one stats message.
type liveFrame struct {
	Action     string           `json:"action"`
	Host       *hostFrame       `json:"host,omitempty"`
	Containers []containerFrame `json:"containers"`
}

// sampler sends a frame a second while somebody is watching. Each lease that
// turns the sampler live acquires the stats hub's streams, one per running
// Meridian container; when the lease lapses it releases them.
type sampler struct {
	hub  *statsHub
	host *hostMetrics
	send func(frame []byte) bool
	log  *slog.Logger
	now  func() time.Time

	frameEvery time.Duration

	lease   lease  // owned by run
	release func() // owned by run; nil while nobody watches
}

func newSampler(hub *statsHub, host *hostMetrics, send func([]byte) bool, log *slog.Logger, now func() time.Time) *sampler {
	return &sampler{
		hub:        hub,
		host:       host,
		send:       send,
		log:        log,
		now:        now,
		frameEvery: frameInterval,
		lease:      lease{now: now},
	}
}

// run is the live loop. It owns the lease: watch seconds arrive on watches,
// and the frame ticker notices when the lease has lapsed.
func (s *sampler) run(ctx context.Context, watches <-chan int) {
	defer recoverPanic(s.log, "sampler")
	ticker := time.NewTicker(s.frameEvery)
	defer ticker.Stop()
	defer s.stopLive()
	for {
		select {
		case <-ctx.Done():
			return
		case seconds := <-watches:
			s.lease.watch(seconds)
			if s.release == nil && s.lease.live() {
				guard(s.log, "start", s.startLive)
			}
		case <-ticker.C:
			if s.release != nil && !s.lease.live() {
				s.stopLive()
			}
			if s.release != nil {
				guard(s.log, "frame", s.sendFrame)
			}
		}
	}
}

func (s *sampler) startLive() {
	s.host.reset()
	s.release = s.hub.acquire()
}

// stopLive releases the hub's streams; they close unless collection holds them.
func (s *sampler) stopLive() {
	if s.release != nil {
		s.release()
		s.release = nil
	}
}

// statsHub keeps one Docker stats stream open for each running Meridian
// container while anyone uses it: the live sampler while someone watches,
// and the collector while collection is on. Both read the same streams.
type statsHub struct {
	docker         *dockerClient
	log            *slog.Logger
	now            func() time.Time
	reconcileEvery time.Duration

	mu    sync.Mutex
	users int
	win   *statsWindow // nil while nobody uses the hub
}

func newStatsHub(docker *dockerClient, log *slog.Logger, now func() time.Time) *statsHub {
	return &statsHub{docker: docker, log: log, now: now, reconcileEvery: reconcileInterval}
}

// statsWindow is the streams of one period of use. The reconcile goroutine
// writes streams and the readers read them, both under mu.
type statsWindow struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	streams map[string]*stream // by full container id
}

// acquire opens the streams for one more user. The returned release (safe to
// call more than once) closes them once the last user is done.
func (h *statsHub) acquire() (release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.users++
	if h.win == nil {
		ctx, cancel := context.WithCancel(context.Background())
		w := &statsWindow{ctx: ctx, cancel: cancel, streams: map[string]*stream{}}
		h.win = w
		go func() {
			defer recoverPanic(h.log, "reconcile loop")
			t := time.NewTicker(h.reconcileEvery)
			defer t.Stop()
			for {
				guard(h.log, "reconcile", func() { h.reconcile(w) })
				select {
				case <-w.ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	}
	var once sync.Once
	return func() { once.Do(h.release) }
}

func (h *statsHub) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.users--
	if h.users <= 0 && h.win != nil {
		h.win.cancel() // and every stats stream with it
		h.win, h.users = nil, 0
	}
}

// each calls fn for every open stream.
func (h *statsHub) each(fn func(id string, st *stream)) {
	h.mu.Lock()
	w := h.win
	h.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, st := range w.streams {
		fn(id, st)
	}
}

// reconcile starts a stream for each running Meridian container that has none,
// and cancels the streams of containers that are gone or whose stream ended.
func (h *statsHub) reconcile(w *statsWindow) {
	ctx, cancel := context.WithTimeout(w.ctx, dockerTimeout)
	defer cancel()
	listed, err := h.docker.listContainers(ctx)
	if err != nil {
		if w.ctx.Err() == nil {
			h.log.Warn("stats: cannot list containers", "error", err)
		}
		return
	}
	want := liveContainerIDs(listed)

	w.mu.Lock()
	defer w.mu.Unlock()
	var failed int
	var firstErr error
	for id, st := range w.streams {
		_, wanted := want[id]
		if wanted && !st.done.Load() {
			continue
		}
		if err := st.failure(); err != nil && wanted {
			failed++
			if firstErr == nil {
				firstErr = err
			}
		}
		st.cancel()
		delete(w.streams, id) // a wanted one is restarted just below
	}
	for id := range want {
		if _, ok := w.streams[id]; !ok {
			w.streams[id] = h.startStream(w.ctx, id)
		}
	}
	if failed > 0 {
		h.log.Warn("stats: streams ended early and are being restarted", "streams", failed, "first_error", firstErr)
	}
}

// liveContainerIDs is the running Meridian containers (the same classify filter
// snapshots use), at most maxLiveContainers of them, lowest ids first.
func liveContainerIDs(listed []listedContainer) map[string]struct{} {
	var ids []string
	for _, c := range listed {
		if c.State != "running" {
			continue
		}
		if _, ok := classify(containerName(c.Names), c.Labels); ok {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	ids = ids[:min(len(ids), maxLiveContainers)]
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

func (h *statsHub) startStream(parent context.Context, id string) *stream {
	ctx, cancel := context.WithCancel(parent)
	st := &stream{cancel: cancel}
	go func() {
		defer st.done.Store(true)
		defer recoverPanic(h.log, "stats stream")
		err := h.docker.streamStats(ctx, id, func(c counters) { st.add(c, h.now()) })
		if ctx.Err() == nil && err != nil && !errors.Is(err, errNotFound) {
			st.fail(err)
		}
	}()
	return st
}

// sendFrame builds this second's frame from the host and the latest two
// samples of every stream, and hands it to the line.
func (s *sampler) sendFrame() {
	frame := liveFrame{Action: "stats", Containers: []containerFrame{}}
	if h, ok := s.host.sample(); ok {
		frame.Host = &h
	}
	now := s.now()
	s.hub.each(func(id string, st *stream) {
		if c, ok := st.frame(id, now); ok {
			frame.Containers = append(frame.Containers, c)
		}
	})
	slices.SortFunc(frame.Containers, func(a, b containerFrame) int { return strings.Compare(a.ID, b.ID) })

	body, err := json.Marshal(frame)
	if err != nil {
		s.log.Error("live stats: cannot encode frame", "error", err)
		return
	}
	s.send(body)
}

// stream holds the latest two samples of one container's stats stream. The
// stream goroutine writes it; the frame loop and the collector read it.
type stream struct {
	cancel context.CancelFunc
	done   atomic.Bool // the goroutine has returned

	mu      sync.Mutex
	prev    counters
	cur     counters
	samples int
	arrived time.Time
	err     error
}

func (st *stream) add(c counters, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.prev, st.cur = st.cur, c
	st.samples++
	st.arrived = now
}

func (st *stream) fail(err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.err = err
}

func (st *stream) failure() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.err
}

// frame is this container's entry, once it has two samples to compare.
func (st *stream) frame(id string, now time.Time) (containerFrame, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.samples < 2 || now.Sub(st.arrived) > staleAfter {
		return containerFrame{}, false
	}
	return frameBetween(id, st.prev, st.cur)
}

// latest is the newest sample, unless the stream has none or has stalled.
func (st *stream) latest(now time.Time) (counters, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.samples < 1 || now.Sub(st.arrived) > staleAfter {
		return counters{}, false
	}
	return st.cur, true
}
