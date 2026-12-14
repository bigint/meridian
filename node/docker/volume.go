package docker

import (
	"context"
	"errors"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// ErrVolumeInUse is a volume Docker won't remove while a container uses it.
var ErrVolumeInUse = errors.New("in use by a container")

func (e *Engine) EnsureVolume(ctx context.Context, name string, labels map[string]string) error {
	_, err := e.docker.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:   name,
		Driver: "local",
		Labels: labels,
	})
	if err != nil {
		return api("create volume "+name, err)
	}
	return nil
}

func (e *Engine) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, err := e.docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err == nil {
		return true, nil
	}
	if IsNotFound(err) {
		return false, nil
	}
	return false, api("inspect volume "+name, err)
}

func (e *Engine) RemoveVolume(ctx context.Context, name string) error {
	_, err := e.docker.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
	if err == nil || IsNotFound(err) {
		return nil
	}
	if cerrdefs.IsConflict(err) {
		return fmt.Errorf("volume %s is %w", name, ErrVolumeInUse)
	}
	return api("remove volume "+name, err)
}

// VolumeSizes is the bytes each volume holds, by name; one Docker can't measure is left out. The
// df `type` list keeps Docker from sizing every image and container too.
func (e *Engine) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	usage, err := e.WithTimeout(0).docker.DiskUsage(ctx, client.DiskUsageOptions{Volumes: true, Verbose: true})
	if err != nil {
		return nil, api("measure volumes", err)
	}
	// Docker writes -1 for a size it doesn't know.
	sizes := map[string]int64{}
	for _, v := range usage.Volumes.Items {
		if v.UsageData != nil && v.UsageData.Size >= 0 {
			sizes[v.Name] = v.UsageData.Size
		}
	}
	return sizes, nil
}
