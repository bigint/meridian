package reconcile

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

const movesBlock = 512

var (
	errMoveNoContainer = errors.New("no container of the service is on this server")
	errMoveNoVolume    = errors.New("the unit has no volume")
)

func moveNotMounted(volume string) error {
	return fmt.Errorf("its container doesn't mount volume %s", volume)
}

func moveRunning(name string) error {
	return fmt.Errorf("a container of the service runs here: %s", name)
}

func moveRead(err error) error {
	return fmt.Errorf("read the volume's data from Meridian: %w", err)
}

func moveRoot(err error) error {
	return fmt.Errorf("write the volume's root: %w", err)
}

// Exports stops the services moving off this node and sends their volumes. A failed move
// redeploys the service here: nothing else would start it.
func (n *node) Exports(desired *proto.Desired) error {
	listed := map[uuid.UUID]uuid.UUID{}
	for _, export := range desired.Exports {
		listed[export.Service] = export.Deployment
	}
	for _, service := range sortedUUIDs(n.State.Exporting) {
		deployment := n.State.Exporting[service]
		if want, ok := listed[service]; ok && want == deployment {
			continue
		}
		delete(n.State.Exporting, service)
		for key, record := range n.State.Units {
			if record.Service == service {
				record.Fingerprint = ""
				n.State.Units[key] = record
			}
		}
		slog.Info("no longer moving off this server", "service", service.String())
	}
	for _, export := range desired.Exports {
		was, ok := n.State.Exporting[export.Service]
		n.State.Exporting[export.Service] = export.Deployment
		if !ok || was != export.Deployment {
			slog.Info(fmt.Sprintf("moving off this server with deployment %s: stopping it", export.Deployment), "service", export.Service.String())
		}
	}
	if err := n.Store.Save(&n.State); err != nil {
		return err
	}
	for _, export := range desired.Exports {
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		sent := n.export(export)
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		if sent == nil {
			continue
		}
		message := sent.Error()
		slog.Warn("move: "+message, "service", export.Service.String())
		if export.Upload {
			if err := n.API.VolumeFailed(context.Background(), export.Deployment, message); err != nil {
				slog.Warn("move: "+err.Error(), "service", export.Service.String())
			}
		}
	}
	return nil
}

func (n *node) export(export proto.Export) error {
	app := proto.AppName(export.Service)
	containers, err := n.Engine.List(context.Background(), [][2]string{{proto.AppLabel, app}})
	if err != nil {
		return err
	}
	for _, container := range containers {
		if movesStopped(container.State) {
			continue
		}
		if err := n.Engine.Retire(context.Background(), container.ID, proxyStopTimeout); err != nil {
			return err
		}
		slog.Info("stopped "+container.Name, "service", export.Service.String())
	}
	if !export.Upload {
		return nil
	}
	var newest *docker.Summary
	for i := range containers {
		if newest == nil || containers[i].Created >= newest.Created {
			newest = &containers[i]
		}
	}
	if newest == nil {
		return errMoveNoContainer
	}
	volume := proto.VolumeName(export.Volume)
	path, err := n.Engine.MountOf(context.Background(), newest.ID, volume)
	if err != nil {
		return err
	}
	if path == "" {
		return moveNotMounted(volume)
	}
	slog.Info("sending its volume at "+path+" to Meridian", "service", export.Service.String())
	archive, err := n.Engine.Archive(context.Background(), newest.ID, path)
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := n.API.SendVolume(context.Background(), export.Deployment, archive); err != nil {
		return err
	}
	slog.Info("sent its volume", "service", export.Service.String())
	return nil
}

func movesStopped(state docker.State) bool {
	return state == docker.StateCreated || state == docker.StateExited || state == docker.StateDead
}

// RestoresOver forgets volumes made for moves Meridian no longer lists.
func (n *node) RestoresOver(desired *proto.Desired) {
	moving := map[uuid.UUID]uuid.UUID{}
	for _, unit := range desired.Units {
		if unit.VolumeFrom != nil {
			moving[unit.Service] = *unit.VolumeFrom
		}
	}
	for service, deployment := range n.State.Restored {
		if from, ok := moving[service]; !ok || from != deployment {
			delete(n.State.Restored, service)
		}
	}
}

func (n *node) RestoreDue(unit *proto.Unit) bool {
	if unit.VolumeFrom == nil {
		return false
	}
	restored, ok := n.State.Restored[unit.Service]
	return !ok || restored != *unit.VolumeFrom
}

// Restore makes the unit's volume from the old node's data, once.
func (n *node) Restore(unit *proto.Unit) error {
	if !n.RestoreDue(unit) {
		return nil
	}
	from := *unit.VolumeFrom
	if unit.Volume == nil || unit.VolumeID == nil {
		return errMoveNoVolume
	}
	path := *unit.Volume
	target := newUnitTarget(unit)
	app := proto.AppName(unit.Service)
	volume := proto.VolumeName(*unit.VolumeID)
	slog.Info("making its volume from the old node's data", "unit", unit.Key)
	if err := n.Engine.Pull(n.Shutdown, target.Reference, unit.RegistryAuth); err != nil {
		return err
	}
	containers, err := n.Engine.List(context.Background(), [][2]string{{proto.AppLabel, app}})
	if err != nil {
		return err
	}
	for _, container := range containers {
		if !movesStopped(container.State) {
			return moveRunning(container.Name)
		}
	}
	for _, container := range containers {
		if err := n.Engine.Remove(context.Background(), container.ID); err != nil {
			return err
		}
	}
	holderName := app + "-restore"
	if err := n.Engine.Remove(context.Background(), holderName); err != nil {
		return err
	}
	if err := n.Engine.RemoveVolume(context.Background(), volume); err != nil {
		return err
	}
	labels := map[string]string{
		proto.ServiceIDLabel: unit.Service.String(),
		proto.ProjectIDLabel: unit.Project.String(),
	}
	if err := n.Engine.EnsureVolume(context.Background(), volume, labels); err != nil {
		return err
	}
	holder, err := n.Engine.CreateHolder(context.Background(), holderName, target.Reference, volume, path)
	if err != nil {
		return err
	}
	unpacked := n.unpack(holder, from, path)
	if err := n.Engine.Remove(context.Background(), holder); err != nil {
		slog.Warn(err.Error(), "unit", unit.Key)
	}
	if unpacked != nil {
		return unpacked
	}
	n.State.Restored[unit.Service] = from
	slog.Info("made its volume from the old node's data", "unit", unit.Key)
	return nil
}

// unpack writes the old node's data into the holder. Docker leaves path itself as made, so its
// owner and mode come from the archive's first entry.
func (n *node) unpack(holder string, from uuid.UUID, path string) error {
	response, err := n.API.FetchVolume(context.Background(), from)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	head := make([]byte, movesBlock)
	read, err := io.ReadFull(response.Body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return moveRead(err)
	}
	head = head[:read]
	var root []byte
	if len(head) >= movesBlock && head[156] == tar.TypeDir {
		root = head
	}
	archive := io.MultiReader(bytes.NewReader(head), response.Body)
	if err := n.Engine.Unpack(context.Background(), holder, path, archive); err != nil {
		return err
	}
	if root == nil {
		return nil
	}
	parent, name := movesSplit(path)
	entry, err := movesRootEntry(root, name)
	if err != nil {
		return err
	}
	return n.Engine.Unpack(context.Background(), holder, parent, bytes.NewReader(entry))
}

func movesSplit(path string) (string, string) {
	path = strings.TrimRight(path, "/")
	cut := strings.LastIndex(path, "/")
	if cut < 0 {
		return "/", path
	}
	if cut == 0 {
		return "/", path[1:]
	}
	return path[:cut], path[cut+1:]
}

// movesRootEntry is a tar of one directory, name, with the owner, mode and time of the
// archive's first header.
func movesRootEntry(root []byte, name string) ([]byte, error) {
	mode, err := movesNumeric(root[100:108])
	if err != nil {
		return nil, moveRoot(err)
	}
	uid, err := movesNumeric(root[108:116])
	if err != nil {
		return nil, moveRoot(err)
	}
	gid, err := movesNumeric(root[116:124])
	if err != nil {
		return nil, moveRoot(err)
	}
	mtime, err := movesNumeric(root[136:148])
	if err != nil {
		return nil, moveRoot(err)
	}
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	header := &tar.Header{
		Typeflag: tar.TypeDir,
		Name:     name,
		Mode:     mode,
		Uid:      int(uid),
		Gid:      int(gid),
		ModTime:  time.Unix(mtime, 0),
		Format:   tar.FormatGNU,
	}
	if err := writer.WriteHeader(header); err != nil {
		return nil, moveRoot(err)
	}
	if err := writer.Close(); err != nil {
		return nil, moveRoot(err)
	}
	return out.Bytes(), nil
}

// movesNumeric reads a tar header's number: octal text, or big-endian binary when its first
// byte's top bit is set.
func movesNumeric(field []byte) (int64, error) {
	if len(field) > 0 && field[0]&0x80 != 0 {
		var value int64
		for i, b := range field {
			if i == 0 {
				b &= 0x7f
			}
			value = value<<8 | int64(b)
		}
		return value, nil
	}
	text := strings.Trim(string(field), " \x00")
	value, err := strconv.ParseInt(text, 8, 64)
	if err != nil {
		return 0, fmt.Errorf("numeric field was not a number: %s", text)
	}
	return value, nil
}
