package docker

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/proto"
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
		encoded, err := registryAuth(*auth)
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

// registryAuth is the X-Registry-Auth header: the credentials as JSON, in URL-safe base64.
func registryAuth(auth proto.RegistryAuth) (string, error) {
	credentials := struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{auth.Username, auth.Password}
	encoded, err := json.Marshal(credentials)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(encoded), nil
}

func (e *Engine) hasImage(ctx context.Context, reference string) (bool, error) {
	_, err := e.docker.ImageInspect(ctx, reference)
	if err == nil {
		return true, nil
	}
	if notFound(err) {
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

// UnusedUntagged is the images with no tag that no container, running or not, is made from.
func (e *Engine) UnusedUntagged(ctx context.Context) ([]string, error) {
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
	unused := []string{}
	for _, image := range images.Items {
		if untagged(image.RepoTags) && !used[image.ID] {
			unused = append(unused, image.ID)
		}
	}
	return unused, nil
}

// Older Engines list an untagged image as `<none>:<none>`.
func untagged(tags []string) bool {
	for _, tag := range tags {
		if tag != "<none>:<none>" {
			return false
		}
	}
	return true
}

// RemoveImage removes an image no container uses; one gone, or still in use, is left be.
func (e *Engine) RemoveImage(ctx context.Context, id string) error {
	_, err := e.docker.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	if err == nil || notFound(err) || conflict(err) {
		return nil
	}
	shown := id
	if hex, ok := strings.CutPrefix(id, "sha256:"); ok {
		shown = Short(hex)
	}
	return api("remove image "+shown, err)
}
