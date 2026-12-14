package agent

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const inspectAtOnce = 8

func takeSnapshot(ctx context.Context, engine *docker.Engine, config Config, agentVersion string, collect map[proto.Table]proto.SourceHealth) ([]byte, error) {
	containers, err := listContainers(ctx, engine)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	snapshot := proto.Snapshot{
		AgentVersion: agentVersion,
		MachineID:    config.MachineID,
		Hostname:     config.Hostname,
		Labels:       config.Labels,
		Containers:   containers,
		Collect:      collect,
	}
	if host, ok := hostMemory(); ok {
		snapshot.Host = &host
	}
	// Labels and collect go in key order.
	body, err := json.Marshal(snapshot, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("encode the snapshot: %w", err)
	}
	return body, nil
}

type inspectAnswer struct {
	Details *docker.Details
	Err     error
}

func listContainers(ctx context.Context, engine *docker.Engine) ([]proto.Container, error) {
	// The list only picks what to inspect; the report comes from the inspect.
	listed, err := engine.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, summary := range listed {
		if _, ok := classify(summary.Labels); ok {
			ids = append(ids, summary.ID)
		}
	}
	answers := make([]inspectAnswer, len(ids))
	slots := make(chan struct{}, inspectAtOnce)
	var wait sync.WaitGroup
	for i, id := range ids {
		slots <- struct{}{}
		wait.Go(func() {
			defer func() { <-slots }()
			details, err := engine.Inspect(ctx, id)
			answers[i] = inspectAnswer{Details: details, Err: err}
		})
	}
	wait.Wait()

	var out []proto.Container
	for _, answer := range answers {
		if answer.Err != nil {
			return nil, answer.Err
		}
		// Removed between the list and the inspect.
		if answer.Details == nil {
			continue
		}
		inspected := answer.Details
		class, ok := classify(inspected.Labels)
		if !ok {
			continue
		}
		container := proto.Container{
			ID:      inspected.ID,
			Name:    inspected.Name,
			Image:   inspected.Image,
			Service: class.Service,
			Version: class.Version,
			Kind:    class.Kind,
			State:   inspected.State.String(),
		}
		if inspected.Health != nil {
			health := inspected.Health.String()
			container.Health = &health
		}
		if _, ok := inspected.Started(); ok {
			startedAt := inspected.StartedAt
			container.StartedAt = &startedAt
		}
		if deployment, ok := labelID(inspected.Labels, proto.DeploymentIDLabel); ok {
			container.Deployment = &deployment
		}
		out = append(out, container)
	}
	slices.SortStableFunc(out, func(a, b proto.Container) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}
