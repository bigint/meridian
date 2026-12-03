package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/kaji/docker"
)

// fakeDocker is an in-memory Docker host, trimmed from the deploy package's
// fake: every call is recorded as "<Op> <container name or arg>", and fail
// makes one fail.
type fakeDocker struct {
	mu         sync.Mutex
	calls      []string
	containers []*docker.Container
	images     map[string]string
	fail       map[string]error
	specs      map[string]docker.ContainerSpec // by container name, as created
	n          int
}

func newFake() *fakeDocker {
	return &fakeDocker{images: map[string]string{}, fail: map[string]error{}, specs: map[string]docker.ContainerSpec{}}
}

func (f *fakeDocker) spec(name string) (docker.ContainerSpec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.specs[name]
	return s, ok
}

func fakeID(seed string) string {
	h := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(h[:])
}

func (f *fakeDocker) add(c docker.Container) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.ID == "" {
		c.ID = fakeID("existing/" + c.Name)
	}
	f.containers = append(f.containers, &c)
}

func (f *fakeDocker) record(op, arg string) error {
	f.calls = append(f.calls, op+" "+arg)
	return f.fail[op+" "+arg]
}

func (f *fakeDocker) find(idOrName string) *docker.Container {
	for _, c := range f.containers {
		if c.ID == idOrName || c.Name == idOrName {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) nameOf(id string) string {
	if c := f.find(id); c != nil {
		return c.Name
	}
	return id
}

func (f *fakeDocker) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeDocker) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *fakeDocker) has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.find(name) != nil
}

func (f *fakeDocker) EnsureNetwork(_ context.Context, name, subnet string) error {
	if subnet != "" {
		name += " " + subnet
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record("EnsureNetwork", name)
}

func (f *fakeDocker) Pull(_ context.Context, ref string, _ *docker.RegistryAuth) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Pull", ref); err != nil {
		return err
	}
	if _, ok := f.images[ref]; !ok {
		f.images[ref] = "sha256:" + fakeID("image/"+ref)
	}
	return nil
}

func (f *fakeDocker) ImageID(_ context.Context, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("ImageID", ref); err != nil {
		return "", err
	}
	id, ok := f.images[ref]
	if !ok {
		return "", fmt.Errorf("image %s: %w", ref, docker.ErrNotFound)
	}
	return id, nil
}

func (f *fakeDocker) Create(_ context.Context, name string, s docker.ContainerSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Create", name); err != nil {
		return "", err
	}
	if f.find(name) != nil {
		return "", fmt.Errorf("create %s: %w", name, docker.ErrNameTaken)
	}
	f.n++
	f.specs[name] = s
	c := &docker.Container{
		ID:      fakeID(fmt.Sprintf("new/%s/%d", name, f.n)),
		Name:    name,
		Image:   s.Image,
		ImageID: f.images[s.Image],
		State:   "created",
		Labels:  maps.Clone(s.Labels),
		Created: time.Date(2026, 12, 2, 0, 0, f.n, 0, time.UTC),
	}
	f.containers = append(f.containers, c)
	return c.ID, nil
}

func (f *fakeDocker) Start(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Start", f.nameOf(id)); err != nil {
		return err
	}
	c := f.find(id)
	if c == nil {
		return fmt.Errorf("start %s: %w", id, docker.ErrNotFound)
	}
	c.State = "running"
	return nil
}

func (f *fakeDocker) Stop(_ context.Context, id string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Stop", f.nameOf(id)); err != nil {
		return err
	}
	if c := f.find(id); c != nil {
		c.State = "exited"
	}
	return nil
}

func (f *fakeDocker) Remove(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Remove", f.nameOf(id)); err != nil {
		return err
	}
	f.containers = slices.DeleteFunc(f.containers, func(c *docker.Container) bool { return c.ID == id })
	return nil
}

func (f *fakeDocker) Rename(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Rename", f.nameOf(id)+" "+name); err != nil {
		return err
	}
	c := f.find(id)
	if c == nil {
		return fmt.Errorf("rename %s: %w", id, docker.ErrNotFound)
	}
	c.Name = name
	return nil
}

func (f *fakeDocker) Inspect(_ context.Context, idOrName string) (docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Inspect", f.nameOf(idOrName)); err != nil {
		return docker.Container{}, err
	}
	c := f.find(idOrName)
	if c == nil {
		return docker.Container{}, fmt.Errorf("inspect %s: %w", idOrName, docker.ErrNotFound)
	}
	out := *c
	out.Labels = maps.Clone(c.Labels)
	return out, nil
}

func (f *fakeDocker) List(_ context.Context, labels map[string]string, all bool) ([]docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kv []string
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		kv = append(kv, k+"="+labels[k])
	}
	if err := f.record("List", strings.Join(kv, ",")); err != nil {
		return nil, err
	}
	var out []docker.Container
	for _, c := range f.containers {
		if !all && c.State != "running" {
			continue
		}
		match := true
		for k, v := range labels {
			if c.Labels[k] != v {
				match = false
			}
		}
		if match {
			cc := *c
			cc.Labels = maps.Clone(c.Labels)
			out = append(out, cc)
		}
	}
	return out, nil
}

func (f *fakeDocker) Exec(_ context.Context, container string, cmd []string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return 0, "", f.record("Exec", container+" "+strings.Join(cmd, " "))
}
