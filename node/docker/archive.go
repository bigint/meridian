package docker

import (
	"context"
	"io"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// MountOf is where the container mounts the volume; empty for a container gone or a volume it
// doesn't mount.
func (e *Engine) MountOf(ctx context.Context, id string, volume string) (string, error) {
	inspected, err := e.docker.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		if IsNotFound(err) {
			return "", nil
		}
		return "", api("inspect "+Short(id), err)
	}
	for _, mounted := range inspected.Container.Mounts {
		if mounted.Name == volume {
			return mounted.Destination, nil
		}
	}
	return "", nil
}

// Archive is a tar of path in the container. Entries are named `./…`, the directory itself first.
// The caller closes it.
func (e *Engine) Archive(ctx context.Context, id string, path string) (io.ReadCloser, error) {
	action := "archive " + path + " of " + Short(id)
	archive, err := e.docker.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{
		SourcePath: strings.TrimRight(path, "/") + "/.",
	})
	if err != nil {
		return nil, api(action, err)
	}
	return &archiveReader{body: archive.Content, action: action}, nil
}

// archiveReader says what was being read when the archive broke.
type archiveReader struct {
	body   io.ReadCloser
	action string
}

func (a *archiveReader) Read(p []byte) (int, error) {
	n, err := a.body.Read(p)
	if err != nil && err != io.EOF {
		return n, api(a.action, err)
	}
	return n, err
}

func (a *archiveReader) Close() error {
	return a.body.Close()
}

// Unpack writes the tar into path in the container. No timeout: Docker answers once all of it is
// unpacked.
func (e *Engine) Unpack(ctx context.Context, id string, path string, tar io.Reader) error {
	_, err := e.WithTimeout(0).docker.CopyToContainer(ctx, id, client.CopyToContainerOptions{
		DestinationPath:           path,
		Content:                   tar,
		AllowOverwriteDirWithFile: true,
		CopyUIDGID:                true,
	})
	if err != nil {
		return api("unpack into "+path+" of "+Short(id), err)
	}
	return nil
}

// CreateHolder makes a container that only holds the volume at path, to unpack into.
func (e *Engine) CreateHolder(ctx context.Context, name string, image string, volume string, path string) (string, error) {
	created, err := e.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: image,
			Cmd:   []string{"true"},
		},
		HostConfig: &container.HostConfig{
			Mounts: []mount.Mount{{
				Type:   mount.TypeVolume,
				Source: volume,
				Target: path,
				// An empty volume isn't filled from the image.
				VolumeOptions: &mount.VolumeOptions{NoCopy: true},
			}},
			NetworkMode: "none",
		},
		Name: name,
	})
	if err != nil {
		return "", api("create "+name, err)
	}
	return created.ID, nil
}
