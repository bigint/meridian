package reconcile

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// moveStall is how long a volume's transfer may bring nothing at all. Any byte starts it again, so
// a large volume takes as long as it takes. A variable, so tests needn't wait it out.
var moveStall = 10 * time.Minute

var errMoveStalled = errors.New("no data of the volume moved for " + moveStall.String())

// moveData runs one transfer of a volume's data, read through moving, and ends it once it stalls.
func moveData(transfer func(ctx context.Context, moving func(io.Reader) io.Reader) error) error {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stall := time.AfterFunc(moveStall, func() { cancel(errMoveStalled) })
	defer stall.Stop()
	err := transfer(ctx, func(data io.Reader) io.Reader { return &movingData{data, stall} })
	if err != nil && context.Cause(ctx) != nil {
		return context.Cause(ctx)
	}
	return err
}

type movingData struct {
	io.Reader
	stall *time.Timer
}

func (m *movingData) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	if n > 0 {
		m.stall.Reset(moveStall)
	}
	return n, err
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
	if err := n.save(); err != nil && len(desired.Exports) > 0 {
		// Forgotten by a restart, a move would have its service started here again, beside its copy on
		// the new node.
		slog.Warn("moves wait until the state can be saved")
		return nil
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
	containers, err := n.Engine.ListLabelled(context.Background(), proto.AppLabel+"="+app)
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
	newest := newestContainer(containers)
	if newest == nil {
		return errMoveNoContainer
	}
	volume := proto.VolumeName(export.Volume)
	path, err := n.Engine.MountOf(context.Background(), newest.ID, volume)
	if err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("its container doesn't mount volume %s", volume)
	}
	slog.Info("sending its volume at "+path+" to Meridian", "service", export.Service.String())
	err = moveData(func(ctx context.Context, moving func(io.Reader) io.Reader) error {
		archive, err := n.Engine.Archive(ctx, newest.ID, path)
		if err != nil {
			return err
		}
		defer archive.Close()
		return n.API.SendVolume(ctx, export.Deployment, moving(archive))
	})
	if err != nil {
		return err
	}
	slog.Info("sent its volume", "service", export.Service.String())
	return nil
}

// newestContainer is the last made of containers; nil when there are none.
func newestContainer(containers []docker.Summary) *docker.Summary {
	var newest *docker.Summary
	for i := range containers {
		if newest == nil || containers[i].Created >= newest.Created {
			newest = &containers[i]
		}
	}
	return newest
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
	app := target.App
	volume := proto.VolumeName(*unit.VolumeID)
	slog.Info("making its volume from the old node's data", "unit", unit.Key)
	if err := n.Engine.Pull(n.Shutdown, target.Reference, unit.RegistryAuth); err != nil {
		return err
	}
	containers, err := n.Engine.ListLabelled(context.Background(), proto.AppLabel+"="+app)
	if err != nil {
		return err
	}
	for _, container := range containers {
		if !movesStopped(container.State) {
			return fmt.Errorf("a container of the service runs here: %s", container.Name)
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
	unpacked := moveData(func(ctx context.Context, moving func(io.Reader) io.Reader) error {
		return n.unpack(ctx, holder, from, path, moving)
	})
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
func (n *node) unpack(ctx context.Context, holder string, from uuid.UUID, path string, moving func(io.Reader) io.Reader) error {
	response, err := n.API.FetchVolume(ctx, from)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data := moving(response.Body)
	head := make([]byte, movesBlock)
	read, err := io.ReadFull(data, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("read the volume's data from Meridian: %w", err)
	}
	head = head[:read]
	var root []byte
	if len(head) >= movesBlock && head[156] == tar.TypeDir {
		root = head
	}
	archive := io.MultiReader(bytes.NewReader(head), data)
	if err := n.Engine.Unpack(ctx, holder, path, archive); err != nil {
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
	return n.Engine.Unpack(ctx, holder, parent, bytes.NewReader(entry))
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
	first, err := tar.NewReader(bytes.NewReader(root)).Next()
	if err != nil {
		return nil, moveRoot(err)
	}
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	header := &tar.Header{
		Typeflag: tar.TypeDir,
		Name:     name,
		Mode:     first.Mode,
		Uid:      first.Uid,
		Gid:      first.Gid,
		ModTime:  first.ModTime,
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
