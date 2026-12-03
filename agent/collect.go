package main

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const collectEvery = 10 * time.Second

// collection runs the collecting sources (the 10-second metrics, and the log
// and HTTP followers) while Meridian asks for them: its answer to each
// snapshot says {"collect": true|false}, and a 409 E_HISTORY_OFF from
// /agent/telemetry stops them until a snapshot says true again. It exists
// only with MERIDIAN_LOGS on.
type collection struct {
	log     *slog.Logger
	sh      *shipper
	sources []func(ctx context.Context) // each runs until its ctx ends

	want chan bool // the latest wish, waiting for run
	on   atomic.Bool
}

// newCollection builds the sources that run while collection is on. They
// share docker's stats streams with the live sampler through hub.
func newCollection(log *slog.Logger, docker *dockerClient, hub *statsHub, sh *shipper, st *state) *collection {
	c := &collection{log: log, sh: sh, want: make(chan bool, 1)}
	sh.state = st
	sh.onHistoryOff = func() { c.set(false) }
	m := newMetricsCollector(docker, hub, sh, log, time.Now)
	fl := newFollower(docker, sh, st)
	fl.log = log
	c.sources = append(c.sources, m.run, fl.run)
	return c
}

// set records whether Meridian wants collection; run acts on the latest.
func (c *collection) set(on bool) {
	for {
		select {
		case c.want <- on:
			return
		default:
			select {
			case <-c.want: // replace an older wish
			default:
			}
		}
	}
}

// collecting reports whether the sources are running, so the snapshot says
// how they are doing.
func (c *collection) collecting() bool { return c.on.Load() }

// run starts and stops the sources as wishes arrive, until ctx ends.
func (c *collection) run(ctx context.Context) {
	defer recoverPanic(c.log, "collection")
	var stop func() // nil while the sources are stopped
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case on := <-c.want:
			switch {
			case on && stop == nil:
				stop = c.start(ctx)
				c.log.Info("collection started: Meridian keeps this server's history")
			case !on && stop != nil:
				stop()
				stop = nil
				c.log.Info("collection stopped: Meridian's history is off")
			}
		}
	}
}

// start runs every source and returns what stops them all.
func (c *collection) start(ctx context.Context) (stop func()) {
	sctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	c.sh.resume()
	c.on.Store(true)
	for _, src := range c.sources {
		wg.Go(func() {
			defer recoverPanic(c.log, "collection source")
			src(sctx)
		})
	}
	return func() {
		cancel()
		c.sh.pause() // empties the queues and lets sources waiting in add go
		wg.Wait()
		c.on.Store(false)
	}
}

// metricsCollector samples the host and every running Meridian container
// every collectEvery and ships one row each. Rates are over that window.
type metricsCollector struct {
	docker *dockerClient
	hub    *statsHub
	sh     *shipper
	log    *slog.Logger
	now    func() time.Time
	host   *hostMetrics // its own: the live sampler's measures 1 s windows

	prev map[string]counters      // each container's sample at the last tick
	meta map[string]containerMeta // inspected once per container

	netRx, netTx uint64
	netAt        time.Time // zero: no baseline
	netWarned    bool      // an unreadable host network has been logged
}

// containerMeta is what a container's rows carry beyond its stats.
type containerMeta struct {
	ids      ids
	cpuLimit float64 // cores; 0 when unlimited
}

func newMetricsCollector(docker *dockerClient, hub *statsHub, sh *shipper, log *slog.Logger, now func() time.Time) *metricsCollector {
	return &metricsCollector{docker: docker, hub: hub, sh: sh, log: log, now: now, host: newHostMetrics()}
}

// run holds the hub's stats streams open and ships a tick's rows every
// collectEvery until ctx ends.
func (m *metricsCollector) run(ctx context.Context) {
	release := m.hub.acquire()
	defer release()
	m.prev, m.meta = map[string]counters{}, map[string]containerMeta{}
	m.host.reset()
	m.sampleNet(m.now())

	t := time.NewTicker(collectEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			guard(m.log, "collect metrics", func() { m.tick(ctx) })
		}
	}
}

func (m *metricsCollector) tick(ctx context.Context) {
	now := m.now()
	ts := now.UTC()

	rx, tx, netOK := m.sampleNet(now)
	if h, ok := m.host.sample(); ok {
		row := hostRow{
			TS: ts, CPUCores: h.CPUCores, Cores: uint32(h.Cores),
			MemUsed: h.MemoryUsed, MemTotal: h.MemoryTotal, Load1: h.Load1,
		}
		if h.DiskUsed != nil && h.DiskTotal != nil {
			row.DiskUsed, row.DiskTotal = *h.DiskUsed, *h.DiskTotal
		}
		if netOK {
			row.NetRx, row.NetTx = rx, tx
		}
		m.sh.add(tableHostMetrics, row)
	}

	latest := map[string]counters{}
	m.hub.each(func(id string, st *stream) {
		if c, ok := st.latest(now); ok {
			latest[id] = c
		}
	})
	for id := range m.prev {
		if _, ok := latest[id]; !ok {
			delete(m.prev, id)
			delete(m.meta, id)
		}
	}
	for id, cur := range latest {
		prev, had := m.prev[id]
		m.prev[id] = cur
		if !had {
			continue // the first sample is the baseline
		}
		f, ok := frameBetween(id, prev, cur)
		if !ok {
			continue
		}
		meta, ok := m.metaFor(ctx, id)
		if !ok || meta.ids.Service == 0 {
			continue // not a service's container (Torii): no row to file it under
		}
		m.sh.add(tableContainerMetrics, containerRow{
			TS: ts, Container: id, ids: meta.ids,
			CPUCores: f.CPUCores, CPULimit: meta.cpuLimit,
			MemUsed: f.MemoryUsed, MemLimit: f.MemoryLimit,
			NetRx: perSecond(f.NetRx), NetTx: perSecond(f.NetTx),
			DiskRead: perSecond(f.DiskRead), DiskWrite: perSecond(f.DiskWrite),
		})
	}
}

// sampleNet reads the host's network counters and reports the rates since the
// last reading. It reports false without a baseline or after a failed read.
func (m *metricsCollector) sampleNet(now time.Time) (rx, tx uint64, ok bool) {
	curRx, curTx, err := m.host.readNet()
	if err != nil {
		if !m.netWarned {
			m.log.Warn("collect metrics: cannot read the host's network counters; host net_rx and net_tx are sent as 0", "error", err)
			m.netWarned = true
		}
		m.netAt = time.Time{}
		return 0, 0, false
	}
	prevRx, prevTx, prevAt := m.netRx, m.netTx, m.netAt
	m.netRx, m.netTx, m.netAt = curRx, curTx, now
	seconds := now.Sub(prevAt).Seconds()
	if prevAt.IsZero() || seconds <= 0 {
		return 0, 0, false
	}
	rate := func(cur, prev uint64) uint64 {
		if cur < prev { // counter reset
			return 0
		}
		return perSecond(float64(cur-prev) / seconds)
	}
	return rate(curRx, prevRx), rate(curTx, prevTx), true
}

// metaFor is container id's ids and CPU limit, inspected once and cached.
func (m *metricsCollector) metaFor(ctx context.Context, id string) (containerMeta, bool) {
	if meta, ok := m.meta[id]; ok {
		return meta, true
	}
	ictx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	in, err := m.docker.inspectContainer(ictx, id)
	if err != nil {
		if !errors.Is(err, errNotFound) && ctx.Err() == nil {
			m.log.Warn("collect metrics: cannot inspect a container", "container", short(id), "error", err)
		}
		return containerMeta{}, false
	}
	meta := containerMeta{ids: labelIDs(in.Config.Labels)}
	hc := in.HostConfig
	switch {
	case hc.NanoCPUs > 0:
		meta.cpuLimit = roundTo(float64(hc.NanoCPUs)/1e9, 3)
	case hc.CPUQuota > 0 && hc.CPUPeriod > 0:
		meta.cpuLimit = roundTo(float64(hc.CPUQuota)/float64(hc.CPUPeriod), 3)
	}
	m.meta[id] = meta
	return meta, true
}

// perSecond rounds a rate to whole bytes a second, the columns' type.
func perSecond(v float64) uint64 {
	if !(v > 0) || math.IsInf(v, 0) {
		return 0
	}
	return uint64(math.Round(v))
}

// startCollection, with MERIDIAN_LOGS on, runs the shipper, the saved
// positions and the collection, which waits for Meridian to ask before it
// collects anything. The returned channel closes once all have stopped after
// ctx ends.
func (a *agent) startCollection(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if !a.cfg.logs {
		close(done)
		return done
	}
	st := loadState(a.cfg.stateDir, a.log)
	sh := newShipper(a.cfg, newTelemetryClient(a.cfg.pin))
	sh.log = a.log
	a.collect = newCollection(a.log, a.docker, a.hub, sh, st)
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		wg.Go(func() { sh.run(ctx) })
		wg.Go(func() { st.run(ctx) })
		a.collect.run(ctx)
		wg.Wait()
		// Every sender has returned, so no accepted batch can move a
		// position after this last save.
		st.flush()
	}()
	return done
}
