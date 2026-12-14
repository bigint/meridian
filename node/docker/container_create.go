package docker

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Create makes the container. Logs rotate at 10 MB, three files: Docker's default keeps them
// forever.
func (e *Engine) Create(ctx context.Context, name string, spec Spec) (string, error) {
	config := &container.Config{
		Image:  spec.Image,
		Env:    spec.Env,
		Labels: spec.Labels,
	}
	if len(spec.Entrypoint) > 0 {
		config.Entrypoint = spec.Entrypoint
	}
	if len(spec.Cmd) > 0 {
		config.Cmd = spec.Cmd
	}
	if !spec.Healthcheck {
		config.Healthcheck = &container.HealthConfig{Test: []string{"NONE"}}
	}
	if spec.StopTimeout != nil {
		seconds := int64(*spec.StopTimeout / time.Second)
		if seconds > math.MaxInt {
			seconds = math.MaxInt
		}
		stopTimeout := int(seconds)
		config.StopTimeout = &stopTimeout
	}
	host := &container.HostConfig{
		Binds:         spec.Binds,
		RestartPolicy: spec.Restart.policy(),
		LogConfig: container.LogConfig{
			Type:   "json-file",
			Config: map[string]string{"max-size": "10m", "max-file": "3"},
		},
		NetworkMode: container.NetworkMode(spec.Network),
	}
	if len(spec.CapDrop) > 0 {
		host.CapDrop = spec.CapDrop
	}
	if len(spec.Sysctls) > 0 {
		host.Sysctls = spec.Sysctls
	}
	if len(spec.DNS) > 0 {
		host.DNS = spec.DNS
	}
	if spec.Limits.Memory != nil {
		host.Memory = *spec.Limits.Memory
		host.MemorySwap = *spec.Limits.Memory
	}
	if spec.Limits.NanoCPUs != nil {
		host.NanoCPUs = *spec.Limits.NanoCPUs
	}
	host.PidsLimit = spec.Limits.Pids
	options := client.ContainerCreateOptions{
		Config:     config,
		HostConfig: host,
		Name:       name,
	}
	// Only a network of its own gives it an endpoint.
	if spec.Network != "host" && !strings.HasPrefix(spec.Network, "container:") {
		endpoint := &network.EndpointSettings{}
		if len(spec.Aliases) > 0 {
			endpoint.Aliases = spec.Aliases
		}
		if spec.Address != nil {
			endpoint.IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: *spec.Address}
		}
		options.NetworkingConfig = &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{spec.Network: endpoint},
		}
	}
	created, err := e.docker.ContainerCreate(ctx, options)
	if err != nil {
		if conflict(err) {
			return "", fmt.Errorf("create %s: the name is taken", name)
		}
		return "", api("create "+name, err)
	}
	return created.ID, nil
}
