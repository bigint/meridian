package agent

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	collectEvery = 10 * time.Second
	statsAtOnce  = 8
)

// netSample is the host's network counters at a moment.
type netSample struct {
	Rx uint64
	Tx uint64
	At time.Time
}

// containerSample is a container's counters, with what to file its rows under.
type containerSample struct {
	IDs      proto.IDs
	Counters docker.Counters
}

type metrics struct {
	Docker    *docker.Engine
	Shipper   *shipper
	Host      *hostMetrics
	Prev      map[string]docker.Counters
	Net       *netSample
	NetWarned bool
}

func newMetrics(engine *docker.Engine, shipper *shipper) *metrics {
	return &metrics{
		Docker:  engine,
		Shipper: shipper,
		Host:    newHostMetrics(),
		Prev:    map[string]docker.Counters{},
	}
}

func (m *metrics) Run(ctx context.Context) {
	m.Host.Reset()
	m.sampleNet()
	ticker := time.NewTicker(collectEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.tick(ctx)
		}
	}
}

func (m *metrics) tick(ctx context.Context) {
	ts := time.Now().UTC()
	netRx, netTx := m.sampleNet()
	if host, ok := m.Host.Sample(); ok {
		m.Shipper.AddMetric(proto.HostRow{
			Ts:       ts,
			CPUCores: host.CPUCores,
			Cores:    host.Cores,
			MemUsed:  host.MemoryUsed,
			MemTotal: host.MemoryTotal,
			Load1:    host.Load1,
			DiskUsed: host.DiskUsed,
			NetRx:    netRx,
			NetTx:    netTx,
		})
	}

	latest, ok := m.sampleContainers(ctx)
	if ctx.Err() != nil || !ok {
		return
	}
	for id := range m.Prev {
		if _, ok := latest[id]; !ok {
			delete(m.Prev, id)
		}
	}
	for id, sample := range latest {
		prev, known := m.Prev[id]
		m.Prev[id] = sample.Counters
		// The first sample is the baseline.
		if !known {
			continue
		}
		rates, ok := sample.Counters.Since(prev)
		if !ok {
			continue
		}
		m.Shipper.AddMetric(proto.ContainerRow{
			Ts:        ts,
			Container: id,
			IDs:       sample.IDs,
			CPUCores:  rates.CPUCores,
			MemUsed:   rates.MemoryUsed,
			NetRx:     perSecond(rates.NetRx),
			NetTx:     perSecond(rates.NetTx),
			DiskRead:  perSecond(rates.DiskRead),
			DiskWrite: perSecond(rates.DiskWrite),
		})
	}
}

type statsAnswer struct {
	ID       string
	IDs      proto.IDs
	Counters *docker.Counters
	Err      error
}

// sampleContainers reads only a service's containers (not the proxy).
func (m *metrics) sampleContainers(ctx context.Context) (map[string]containerSample, bool) {
	listed, err := m.Docker.ListAll(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("collect metrics: cannot list containers", "error", err.Error())
		}
		return nil, false
	}
	var answers []*statsAnswer
	for _, container := range listed {
		if container.State != docker.StateRunning {
			continue
		}
		if _, ok := classify(container.Labels); !ok {
			continue
		}
		ids := labelIDs(container.Labels)
		if ids.Service == uuid.Nil {
			continue
		}
		answers = append(answers, &statsAnswer{ID: container.ID, IDs: ids})
	}
	slots := make(chan struct{}, statsAtOnce)
	var wait sync.WaitGroup
	for _, answer := range answers {
		slots <- struct{}{}
		wait.Go(func() {
			defer func() { <-slots }()
			answer.Counters, answer.Err = m.Docker.StatsOnce(ctx, answer.ID)
		})
	}
	wait.Wait()

	latest := map[string]containerSample{}
	failed := 0
	firstError := ""
	for _, answer := range answers {
		switch {
		case answer.Err != nil:
			failed++
			if firstError == "" {
				firstError = answer.Err.Error()
			}
		case answer.Counters != nil:
			latest[answer.ID] = containerSample{IDs: answer.IDs, Counters: *answer.Counters}
		}
		// No counters: stopped or removed since the list.
	}
	if firstError != "" && ctx.Err() == nil {
		slog.Warn("collect metrics: cannot read containers' stats",
			"containers", failed,
			"first_error", firstError)
	}
	return latest, true
}

// sampleNet is the host's network rates since the last sample; zero for the first.
func (m *metrics) sampleNet() (int64, int64) {
	rx, tx, err := readNet()
	if err != nil {
		if !m.NetWarned {
			slog.Warn("collect metrics: cannot read the host's network counters; host net_rx and net_tx are sent as 0",
				"error", err.Error())
			m.NetWarned = true
		}
		m.Net = nil
		return 0, 0
	}
	now := time.Now()
	prev := m.Net
	m.Net = &netSample{Rx: rx, Tx: tx, At: now}
	if prev == nil {
		return 0, 0
	}
	seconds := now.Sub(prev.At).Seconds()
	if seconds <= 0 {
		return 0, 0
	}
	// A counter that went down was reset.
	rate := func(cur, prev uint64) int64 {
		if cur < prev {
			return 0
		}
		return perSecond(float64(cur-prev) / seconds)
	}
	return rate(rx, prev.Rx), rate(tx, prev.Tx)
}

func perSecond(rate float64) int64 {
	if rate > 0 && !math.IsInf(rate, 0) {
		return int64(math.Round(rate))
	}
	return 0
}
