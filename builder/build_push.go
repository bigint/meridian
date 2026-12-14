package main

// BuildKit can't push itself: its network, where build code runs, is kept off the builder and
// every private address.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bigint/meridian/proto"
)

const lockRetry = time.Second

type Descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

// Document is an index, which lists manifests, or a manifest, which lists a config and layers.
type Document struct {
	Manifests []Descriptor `json:"manifests"`
	Config    *Descriptor  `json:"config"`
	Layers    []Descriptor `json:"layers"`
}

func layoutError(text string) error {
	return fmt.Errorf("the exported image: %s", text)
}

// pushImage pushes the OCI layout BuildKit exported to image: the pushed digest.
func pushImage(ctx context.Context, layout, image string, registry *Registry, lock string, log *BuildLog) (string, error) {
	target := proto.ParseImageRef(image)
	_, repository, _ := strings.Cut(target.Repo, "/")
	_, index, err := readDocument(filepath.Join(layout, "index.json"))
	if err != nil {
		return "", err
	}
	if len(index.Manifests) != 1 {
		return "", layoutError(fmt.Sprintf("index.json lists %d images, not one", len(index.Manifests)))
	}
	top := index.Manifests[0]

	held, err := holdLock(ctx, lock, log)
	if err != nil {
		return "", err
	}
	defer held.Close()
	log.Line("Pushing " + image)
	p := &pusher{
		registry:   registry,
		layout:     layout,
		repository: repository,
		log:        log,
		done:       map[string]bool{},
	}
	if err := p.all(ctx, top, target.Tag); err != nil {
		if ctx.Err() != nil {
			return "", errCancelled
		}
		return "", err
	}
	log.Line(fmt.Sprintf("Pushed %s@%s", image, top.Digest))
	return top.Digest, nil
}

// pusher pushes one layout's blobs and manifests to a repository, each blob once.
type pusher struct {
	registry   *Registry
	layout     string
	repository string
	log        *BuildLog
	done       map[string]bool
}

// all pushes top under tag: one image, or an index and each image it lists.
func (p *pusher) all(ctx context.Context, top Descriptor, tag string) error {
	body, document, err := readDocument(p.blobPath(top))
	if err != nil {
		return err
	}
	if len(document.Manifests) == 0 {
		return p.image(ctx, top, tag, body, document)
	}
	for _, child := range document.Manifests {
		childBody, childDocument, err := readDocument(p.blobPath(child))
		if err != nil {
			return err
		}
		if err := p.image(ctx, child, child.Digest, childBody, childDocument); err != nil {
			return err
		}
	}
	return p.registry.PutManifest(ctx, p.repository, tag, top.MediaType, body)
}

func (p *pusher) image(ctx context.Context, manifest Descriptor, reference string, body []byte, document Document) error {
	if document.Config == nil {
		return layoutError(manifest.Digest + " has no config")
	}
	blobs := append([]Descriptor{*document.Config}, document.Layers...)
	for _, blob := range blobs {
		if err := p.blob(ctx, blob); err != nil {
			return err
		}
	}
	return p.registry.PutManifest(ctx, p.repository, reference, manifest.MediaType, body)
}

func (p *pusher) blob(ctx context.Context, blob Descriptor) error {
	if p.done[blob.Digest] {
		return nil
	}
	exists, err := p.registry.HasBlob(ctx, p.repository, blob.Digest)
	if err != nil {
		return err
	}
	if exists {
		p.log.Line(fmt.Sprintf("  %s exists", shortDigest(blob.Digest)))
	} else {
		if err := p.registry.UploadBlob(ctx, p.repository, blob.Digest, p.blobPath(blob), blob.Size); err != nil {
			return err
		}
		p.log.Line(fmt.Sprintf("  %s pushed, %s", shortDigest(blob.Digest), sizeText(blob.Size)))
	}
	p.done[blob.Digest] = true
	return nil
}

// blobPath: `sha256:<hex>` is at `blobs/sha256/<hex>`.
func (p *pusher) blobPath(descriptor Descriptor) string {
	return filepath.Join(p.layout, "blobs", strings.Replace(descriptor.Digest, ":", "/", 1))
}

// readDocument reads and decodes the JSON file at path: its bytes and what they say.
func readDocument(path string) ([]byte, Document, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, Document{}, fmt.Errorf("reading the exported image: %s: %w", path, err)
	}
	var document Document
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, Document{}, fmt.Errorf("the exported image: %s: %w", path, err)
	}
	return body, document, nil
}

// holdLock takes the registry's lock shared, so the garbage collector, which takes it alone, never
// deletes a blob mid-push. Closing the file lets it go.
func holdLock(ctx context.Context, path string, log *BuildLog) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("the registry's lock %s: %w", path, err)
	}
	waited := false
	for {
		// Never blocks: a lock the collector holds is tried again.
		err := unix.Flock(int(file.Fd()), unix.LOCK_SH|unix.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			file.Close()
			return nil, fmt.Errorf("the registry's lock %s: %w", path, err)
		}
		if !waited {
			log.Line("Waiting for the registry's cleanup to finish")
			waited = true
		}
		select {
		case <-time.After(lockRetry):
		case <-ctx.Done():
			file.Close()
			return nil, errCancelled
		}
	}
}

// shortDigest is a digest's first 12 hex digits.
func shortDigest(digest string) string {
	hex := strings.TrimPrefix(digest, "sha256:")
	return hex[:min(len(hex), 12)]
}

// sizeText is a blob's size for the log: whole kB under a MB, else MB to one decimal.
func sizeText(bytes int64) string {
	const mb = 1 << 20
	if bytes < mb {
		return fmt.Sprintf("%d kB", (bytes+1023)/1024)
	}
	tenths := bytes * 10 / mb
	return fmt.Sprintf("%d.%d MB", tenths/10, tenths%10)
}
