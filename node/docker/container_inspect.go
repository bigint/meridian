package docker

import (
	"context"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Inspect finds a container by id or name; nil for one Docker doesn't have.
func (e *Engine) Inspect(ctx context.Context, name string) (*Details, error) {
	inspected, err := e.docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil {
		if notFound(err) {
			return nil, nil
		}
		return nil, api("inspect "+name, err)
	}
	found := inspected.Container
	details := &Details{
		ID:       found.ID,
		Name:     strings.TrimLeft(found.Name, "/"),
		ImageID:  found.Image,
		State:    StateUnknown,
		Restarts: int64(found.RestartCount),
		Restart:  Restart{Policy: RestartNo},
	}
	if found.State != nil {
		details.State = stateParse(string(found.State.Status))
		details.StartedAt = found.State.StartedAt
		details.FinishedAt = found.State.FinishedAt
		if found.State.Health != nil {
			details.Health = healthParse(found.State.Health.Status)
		}
	}
	if found.Config != nil {
		details.Image = found.Config.Image
		details.Labels = found.Config.Labels
	}
	if found.HostConfig != nil {
		details.Restart = restartParse(found.HostConfig.RestartPolicy)
		details.NetworkMode = string(found.HostConfig.NetworkMode)
	}
	if found.NetworkSettings != nil {
		details.Addresses = addresses(found.NetworkSettings.Networks)
	} else {
		details.Addresses = map[string]string{}
	}
	if details.Labels == nil {
		details.Labels = map[string]string{}
	}
	return details, nil
}

func healthParse(status container.HealthStatus) *Health {
	var health Health
	switch status {
	case container.Starting:
		health = HealthStarting
	case container.Healthy:
		health = HealthHealthy
	case container.Unhealthy:
		health = HealthUnhealthy
	default:
		return nil
	}
	return &health
}

// ListAll is every container, running or not.
func (e *Engine) ListAll(ctx context.Context) ([]Summary, error) {
	return e.listFiltered(ctx, client.Filters{})
}

// List is every container with all of these labels, each a key and its value.
func (e *Engine) List(ctx context.Context, labels [][2]string) ([]Summary, error) {
	filters := make(client.Filters)
	for _, label := range labels {
		filters.Add("label", label[0]+"="+label[1])
	}
	return e.listFiltered(ctx, filters)
}

// ListLabelled is every container that has the label, whatever its value.
func (e *Engine) ListLabelled(ctx context.Context, key string) ([]Summary, error) {
	return e.listFiltered(ctx, make(client.Filters).Add("label", key))
}

// ListMounting is every container that mounts the volume, running or not.
func (e *Engine) ListMounting(ctx context.Context, volume string) ([]Summary, error) {
	return e.listFiltered(ctx, make(client.Filters).Add("volume", volume))
}

func (e *Engine) listFiltered(ctx context.Context, filters client.Filters) ([]Summary, error) {
	found, err := e.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, api("list containers", err)
	}
	summaries := make([]Summary, 0, len(found.Items))
	for _, listed := range found.Items {
		summary := Summary{
			ID:        listed.ID,
			ImageID:   listed.ImageID,
			State:     stateParse(string(listed.State)),
			Labels:    listed.Labels,
			Created:   listed.Created,
			Addresses: map[string]string{},
		}
		if len(listed.Names) > 0 {
			summary.Name = strings.TrimLeft(listed.Names[0], "/")
		}
		if summary.Labels == nil {
			summary.Labels = map[string]string{}
		}
		if listed.NetworkSettings != nil {
			summary.Addresses = addresses(listed.NetworkSettings.Networks)
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// addresses is each network's address for the container, leaving out a network that gave none.
func addresses(networks map[string]*network.EndpointSettings) map[string]string {
	found := map[string]string{}
	for name, endpoint := range networks {
		if endpoint == nil || !endpoint.IPAddress.IsValid() {
			continue
		}
		found[name] = endpoint.IPAddress.String()
	}
	return found
}
