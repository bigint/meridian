package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/proto"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
)

// Pull fetches the image; ctx is the shutdown, which interrupts it. A digest already here isn't
// pulled, so a rollback doesn't need the registry up.
func (e *Engine) Pull(ctx context.Context, reference string, auth *proto.RegistryAuth) error {
	action := "pull " + reference
	if proto.ParseImageRef(reference).Digest != nil {
		has, err := e.hasImage(ctx, reference)
		if err != nil {
			return err
		}
		if has {
			return nil
		}
	}
	options := client.ImagePullOptions{}
	if auth != nil {
		encoded, err := authconfig.Encode(registry.AuthConfig{Username: auth.Username, Password: auth.Password})
		if err != nil {
			return api(action, err)
		}
		options.RegistryAuth = encoded
	}
	pulling, cancel := context.WithTimeout(ctx, proto.PullTimeout)
	defer cancel()
	err := e.pull(pulling, reference, options)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New(action + ": interrupted")
	}
	if pulling.Err() != nil {
		return fmt.Errorf("%s: no answer within %s", action, proto.PullTimeout)
	}
	return api(action, err)
}

// pull reads Docker's progress to the end: it fails on the first error Docker reports. The SDK
// sends the reference as its repository and its tag, or its digest in place of the tag.
func (e *Engine) pull(ctx context.Context, reference string, options client.ImagePullOptions) error {
	progress, err := e.docker.ImagePull(ctx, reference, options)
	if err != nil {
		return err
	}
	defer progress.Close()
	return progress.Wait(ctx)
}

func (e *Engine) hasImage(ctx context.Context, reference string) (bool, error) {
	_, err := e.docker.ImageInspect(ctx, reference)
	if err == nil {
		return true, nil
	}
	if IsNotFound(err) {
		return false, nil
	}
	return false, api("inspect image "+reference, err)
}

func (e *Engine) ImageID(ctx context.Context, reference string) (string, error) {
	image, err := e.docker.ImageInspect(ctx, reference)
	if err != nil {
		return "", api("inspect image "+reference, err)
	}
	return image.ID, nil
}

// Unused is the images no container, running or not, is made from, tagged or not.
func (e *Engine) Unused(ctx context.Context) ([]image.Summary, error) {
	containers, err := e.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, container := range containers {
		used[container.ImageID] = true
	}
	images, err := e.docker.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, api("list images", err)
	}
	unused := []image.Summary{}
	for _, item := range images.Items {
		if !used[item.ID] {
			unused = append(unused, item)
		}
	}
	return unused, nil
}

// RemoveUnused removes an image from Unused. Each tag goes by name, as Docker won't remove by ID
// an image with more than one tag unless forced, and force would take one a container was just
// made from. A container made from it since keeps it, as RemoveImage does.
func (e *Engine) RemoveUnused(ctx context.Context, unused image.Summary) error {
	for _, tag := range unused.RepoTags {
		if tag == "<none>:<none>" {
			continue
		}
		_, err := e.docker.ImageRemove(ctx, tag, client.ImageRemoveOptions{PruneChildren: true})
		if err != nil && !IsNotFound(err) && !cerrdefs.IsConflict(err) {
			return api("remove image "+tag, err)
		}
	}
	return e.RemoveImage(ctx, unused.ID)
}

// RemoveImage removes an image no container uses; one gone, or still in use, is left be.
func (e *Engine) RemoveImage(ctx context.Context, id string) error {
	_, err := e.docker.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	if err == nil || IsNotFound(err) || cerrdefs.IsConflict(err) {
		return nil
	}
	shown := id
	if hex, ok := strings.CutPrefix(id, "sha256:"); ok {
		shown = Short(hex)
	}
	return api("remove image "+shown, err)
}
