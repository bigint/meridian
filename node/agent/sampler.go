package agent

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

const frameEvery = 1 * time.Second

type sampler struct {
	Hub    *statsHub
	Outbox *outbox
	Cores  *uint32
	Lease  lease
	// Whether the hub is open for this sampler.
	Watching bool
}

func newSampler(hub *statsHub, outbox *outbox) *sampler {
	return &sampler{Hub: hub, Outbox: outbox}
}

func (s *sampler) Run(ctx context.Context, watches <-chan uint32) {
	defer s.release()
	ticker := time.NewTicker(frameEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case seconds := <-watches:
			s.Lease.Watch(seconds)
			if !s.Watching && s.Lease.Live() {
				s.Cores = nil
				if cores, ok := hostCores(); ok {
					s.Cores = &cores
				}
				s.Hub.Open()
				s.Watching = true
			}
		case <-ticker.C:
			if !s.Lease.Live() {
				s.release()
			}
			if s.Watching {
				s.SendFrame()
			}
		}
	}
}

func (s *sampler) release() {
	if s.Watching {
		s.Hub.Close()
		s.Watching = false
	}
}

func (s *sampler) SendFrame() {
	var host *proto.HostStats
	if s.Cores != nil {
		host = &proto.HostStats{Cores: *s.Cores}
	}
	now := time.Now()
	var containers []proto.ContainerStats
	for id, samples := range s.Hub.CurrentStreams() {
		if frame, ok := samples.Frame(id, now); ok {
			containers = append(containers, frame)
		}
	}
	slices.SortFunc(containers, func(a, b proto.ContainerStats) int {
		return strings.Compare(a.ID, b.ID)
	})
	s.Outbox.Send(proto.FromNode{Type: proto.FromNodeStats, Stats: &proto.StatsFrame{Host: host, Containers: containers}})
}
