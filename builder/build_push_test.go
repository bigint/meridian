package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bigint/meridian/proto"
)

// fakeRegistry keeps what is pushed to it, and refuses a manifest whose blobs it lacks.
type fakeRegistry struct {
	mu        sync.Mutex
	blobs     map[string]string
	manifests map[string]string
	uploads   []string
}

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v2/project-service/")
	switch {
	case r.URL.Path == "/v2/":
	case r.Method == http.MethodHead && strings.HasPrefix(path, "blobs/"):
		if _, ok := f.blobs[strings.TrimPrefix(path, "blobs/")]; !ok {
			w.WriteHeader(http.StatusNotFound)
		}
	case r.Method == http.MethodPost && path == "blobs/uploads/":
		w.Header().Set("Location", "/v2/project-service/blobs/uploads/1?state=kept")
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodPut && path == "blobs/uploads/1":
		body, _ := io.ReadAll(r.Body)
		digest := r.URL.Query().Get("digest")
		if r.URL.Query().Get("state") != "kept" || digest != "sha256:"+proto.SHA256Hex(body) {
			http.Error(w, "digest or state is wrong", http.StatusBadRequest)
			return
		}
		f.blobs[digest] = string(body)
		f.uploads = append(f.uploads, digest)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPut && strings.HasPrefix(path, "manifests/"):
		body, _ := io.ReadAll(r.Body)
		var document Document
		if err := json.Unmarshal(body, &document); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		needs := document.Layers
		if document.Config != nil {
			needs = append(needs, *document.Config)
		}
		for _, blob := range needs {
			if _, ok := f.blobs[blob.Digest]; !ok {
				http.Error(w, "no blob "+blob.Digest, http.StatusBadRequest)
				return
			}
		}
		for _, child := range document.Manifests {
			if _, ok := f.manifests[child.Digest]; !ok {
				http.Error(w, "no manifest "+child.Digest, http.StatusBadRequest)
				return
			}
		}
		f.manifests[strings.TrimPrefix(path, "manifests/")] = string(body)
		w.WriteHeader(http.StatusCreated)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func testRegistry(t *testing.T) (*fakeRegistry, *Registry) {
	t.Helper()
	fake := &fakeRegistry{blobs: map[string]string{}, manifests: map[string]string{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	registry, err := newRegistry(server.Listener.Addr().String(), "test")
	if err != nil {
		t.Fatal(err)
	}
	return fake, registry
}

// layout is an OCI layout on disk, as BuildKit exports one.
type layout struct {
	t   *testing.T
	dir string
}

func (l layout) blob(body string) Descriptor {
	digest := proto.SHA256Hex([]byte(body))
	path := filepath.Join(l.dir, "blobs", "sha256", digest)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o644)); err != nil {
		l.t.Fatal(err)
	}
	return Descriptor{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: "sha256:" + digest, Size: int64(len(body))}
}

func (l layout) document(document Document) Descriptor {
	body, err := json.Marshal(document)
	if err != nil {
		l.t.Fatal(err)
	}
	return l.blob(string(body))
}

func (l layout) index(tops ...Descriptor) {
	body, err := json.Marshal(Document{Manifests: tops})
	if err == nil {
		err = os.WriteFile(filepath.Join(l.dir, "index.json"), body, 0o644)
	}
	if err != nil {
		l.t.Fatal(err)
	}
}

func testLock(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "registry.lock")
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

const testImage = "100.64.0.2:5000/project-service:dtag"

func TestPushImage(t *testing.T) {
	fake, registry := testRegistry(t)
	l := layout{t: t, dir: t.TempDir()}
	config, shared, own := l.blob("config"), l.blob("shared layer"), l.blob("own layer")
	fake.blobs[shared.Digest] = "shared layer"
	// The same layer twice goes up once.
	top := l.document(Document{Config: &config, Layers: []Descriptor{shared, own, own}})
	l.index(top)

	digest, err := pushImage(context.Background(), l.dir, testImage, registry, testLock(t), &BuildLog{})
	if err != nil {
		t.Fatal(err)
	}
	if digest != top.Digest {
		t.Errorf("got digest %s, want %s", digest, top.Digest)
	}
	if want := []string{config.Digest, own.Digest}; !slices.Equal(fake.uploads, want) {
		t.Errorf("uploaded %v, want %v", fake.uploads, want)
	}
	if got := "sha256:" + proto.SHA256Hex([]byte(fake.manifests["dtag"])); got != top.Digest {
		t.Errorf("the tag holds %s, want %s", got, top.Digest)
	}
}

func TestPushIndex(t *testing.T) {
	fake, registry := testRegistry(t)
	l := layout{t: t, dir: t.TempDir()}
	config, layer := l.blob("config"), l.blob("layer")
	image := l.document(Document{Config: &config, Layers: []Descriptor{layer}})
	attestation := l.document(Document{Config: &config})
	top := l.document(Document{Manifests: []Descriptor{image, attestation}})
	l.index(top)

	digest, err := pushImage(context.Background(), l.dir, testImage, registry, testLock(t), &BuildLog{})
	if err != nil || digest != top.Digest {
		t.Fatalf("got %s, %v, want %s", digest, err, top.Digest)
	}
	for _, reference := range []string{"dtag", image.Digest, attestation.Digest} {
		if fake.manifests[reference] == "" {
			t.Errorf("no manifest at %s", reference)
		}
	}
}

func TestPushRefusesABrokenLayout(t *testing.T) {
	for name, make := range map[string]func(layout){
		"no index":     func(layout) {},
		"two images":   func(l layout) { l.index(l.document(Document{}), l.document(Document{})) },
		"no config":    func(l layout) { l.index(l.document(Document{})) },
		"missing blob": func(l layout) { l.index(Descriptor{Digest: "sha256:missing"}) },
	} {
		t.Run(name, func(t *testing.T) {
			fake, registry := testRegistry(t)
			l := layout{t: t, dir: t.TempDir()}
			make(l)
			if digest, err := pushImage(context.Background(), l.dir, testImage, registry, testLock(t), &BuildLog{}); err == nil {
				t.Errorf("pushed %s", digest)
			}
			if len(fake.manifests) != 0 {
				t.Errorf("left manifests %v", fake.manifests)
			}
		})
	}
}

func TestPushWaitsForTheCollector(t *testing.T) {
	fake, registry := testRegistry(t)
	l := layout{t: t, dir: t.TempDir()}
	config := l.blob("config")
	l.index(l.document(Document{Config: &config}))
	lock := testLock(t)
	collector, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	if err := unix.Flock(int(collector.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	log := &BuildLog{}
	if _, err := pushImage(ctx, l.dir, testImage, registry, lock, log); !errors.Is(err, errCancelled) {
		t.Errorf("got %v, want errCancelled", err)
	}
	if len(fake.uploads) != 0 {
		t.Errorf("uploaded %v while the collector ran", fake.uploads)
	}
	if text := fmt.Sprintf("%s", log.take()); !strings.Contains(text, "Waiting for the registry's cleanup") {
		t.Errorf("the log says %q", text)
	}
}
