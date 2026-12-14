package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// DropVolumes deletes a listed volume once no unit here is to mount it and no container mounting
// it runs.
func (n *node) DropVolumes(desired *proto.Desired) {
	listed := map[uuid.UUID]struct{}{}
	for _, id := range desired.DropVolumes {
		listed[id] = struct{}{}
	}
	for id := range n.VolumesDropped {
		if _, ok := listed[id]; !ok {
			delete(n.VolumesDropped, id)
		}
	}
	for id := range n.VolumesKept {
		if _, ok := listed[id]; !ok {
			delete(n.VolumesKept, id)
		}
	}
	if len(listed) == 0 {
		return
	}
	mounted := map[uuid.UUID]struct{}{}
	for _, unit := range desired.Units {
		if unit.VolumeID != nil {
			mounted[*unit.VolumeID] = struct{}{}
		}
	}
	for _, id := range sortedUUIDs(listed) {
		if n.Shutdown.Err() != nil {
			return
		}
		if _, ok := mounted[id]; ok {
			continue
		}
		if _, ok := n.VolumesDropped[id]; ok {
			continue
		}
		volume := proto.VolumeName(id)
		deleted, err := n.dropVolume(volume)
		if err == nil {
			if deleted {
				slog.Info("deleted volume " + volume)
			}
			delete(n.VolumesKept, id)
			n.VolumesDropped[id] = struct{}{}
			continue
		}
		reason := err.Error()
		if have, ok := n.VolumesKept[id]; !ok || have != reason {
			slog.Warn(fmt.Sprintf("volume %s kept for now: %s", volume, reason))
			n.VolumesKept[id] = reason
		}
	}
}

// dropVolume deletes the volume; false when there was none. The error says why it is kept.
func (n *node) dropVolume(volume string) (bool, error) {
	exists, err := n.Engine.VolumeExists(context.Background(), volume)
	if err != nil || !exists {
		return false, err
	}
	containers, err := n.Engine.ListMounting(context.Background(), volume)
	if err != nil {
		return false, err
	}
	for _, container := range containers {
		if !movesStopped(container.State) {
			return false, fmt.Errorf("its container %s is %s", container.Name, container.State)
		}
	}
	for _, container := range containers {
		if err := n.Engine.Remove(context.Background(), container.ID); err != nil {
			return false, err
		}
	}
	err = n.Engine.RemoveVolume(context.Background(), volume)
	if errors.Is(err, docker.ErrVolumeInUse) {
		return false, errors.New("another container uses it")
	}
	return err == nil, err
}
