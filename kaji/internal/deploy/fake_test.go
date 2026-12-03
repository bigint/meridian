package deploy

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

// fakeDocker is an in-memory Docker host. Start, Stop, Remove and Rename take
// container IDs only, like the runner must; Inspect takes an ID or a name.
type fakeDocker struct {
	mu sync.Mutex

	calls      []string // "<Op> <container name or arg>", in order
	containers []*fakeCtr
	specs      map[string]docker.ContainerSpec // by container name at create
	networks   map[string]bool
	images     map[string]string // ref → image ID, set by Pull
	pulls      map[string]*docker.RegistryAuth
	execs      [][]string
	n          int

	// exec answers an Exec; nil answers exit 0 with no output.
	exec func(container string, cmd []string) (int, string, error)
	// startState overrides the state a container (by name) has after Start.
	startState map[string]string
	// health sets the health of a container (by name) after Start; a slice
	// is consumed one entry per Inspect, the last one sticking.
	health map[string][]string
	// fail makes the call "<Op> <name or arg>" fail with the error.
	fail map[string]error
}

type fakeCtr struct {
	docker.Container
	healthSeq []string
}

func newFake() *fakeDocker {
	return &fakeDocker{
		specs:      map[string]docker.ContainerSpec{},
		networks:   map[string]bool{},
		images:     map[string]string{},
		pulls:      map[string]*docker.RegistryAuth{},
		startState: map[string]string{},
		health:     map[string][]string{},
		fail:       map[string]error{},
	}
}

func fakeID(seed string) string {
	h := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(h[:])
}

// add puts an existing container on the host and returns it.
func (f *fakeDocker) add(c docker.Container) docker.Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.ID == "" {
		c.ID = fakeID("existing/" + c.Name)
	}
	f.containers = append(f.containers, &fakeCtr{Container: c})
	return c
}

func (f *fakeDocker) record(op, arg string) error {
	f.calls = append(f.calls, op+" "+arg)
	return f.fail[op+" "+arg]
}

func (f *fakeDocker) byID(id string) *fakeCtr {
	for _, c := range f.containers {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) byName(name string) *fakeCtr {
	for _, c := range f.containers {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// nameOf is the name to record for an ID; an unknown ID is recorded as is.
func (f *fakeDocker) nameOf(id string) string {
	if c := f.byID(id); c != nil {
		return c.Name
	}
	return id
}

func (f *fakeDocker) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeDocker) get(name string) (docker.Container, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.byName(name); c != nil {
		return c.Container, true
	}
	return docker.Container{}, false
}

func (f *fakeDocker) EnsureNetwork(_ context.Context, name, subnet string) error {
	if subnet != "" {
		name += " " + subnet
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("EnsureNetwork", name); err != nil {
		return err
	}
	f.networks[name] = true
	return nil
}

func (f *fakeDocker) Pull(_ context.Context, ref string, a *docker.RegistryAuth) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Pull", ref); err != nil {
		return err
	}
	f.pulls[ref] = a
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
	if f.byName(name) != nil {
		return "", fmt.Errorf("create %s: %w", name, docker.ErrNameTaken)
	}
	f.n++
	c := &fakeCtr{Container: docker.Container{
		ID:      fakeID(fmt.Sprintf("new/%s/%d", name, f.n)),
		Name:    name,
		Image:   s.Image,
		ImageID: f.images[s.Image],
		State:   "created",
		Labels:  maps.Clone(s.Labels),
		Created: time.Date(2026, 12, 2, 0, 0, f.n, 0, time.UTC),
	}}
	f.containers = append(f.containers, c)
	f.specs[name] = s
	return c.ID, nil
}

func (f *fakeDocker) Start(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Start", f.nameOf(id)); err != nil {
		return err
	}
	c := f.byID(id)
	if c == nil {
		return fmt.Errorf("start %s: %w", id, docker.ErrNotFound)
	}
	c.State = "running"
	if s, ok := f.startState[c.Name]; ok {
		c.State = s
	}
	c.healthSeq = slices.Clone(f.health[c.Name])
	return nil
}

func (f *fakeDocker) Stop(_ context.Context, id string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Stop", f.nameOf(id)); err != nil {
		return err
	}
	c := f.byID(id)
	if c == nil {
		return fmt.Errorf("stop %s: %w", id, docker.ErrNotFound)
	}
	c.State = "exited"
	return nil
}

func (f *fakeDocker) Remove(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Remove", f.nameOf(id)); err != nil {
		return err
	}
	f.containers = slices.DeleteFunc(f.containers, func(c *fakeCtr) bool { return c.ID == id })
	return nil
}

func (f *fakeDocker) Rename(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("Rename", f.nameOf(id)+" "+name); err != nil {
		return err
	}
	c := f.byID(id)
	if c == nil {
		return fmt.Errorf("rename %s: %w", id, docker.ErrNotFound)
	}
	if f.byName(name) != nil {
		return fmt.Errorf("rename to %s: %w", name, docker.ErrNameTaken)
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
	c := f.byID(idOrName)
	if c == nil {
		c = f.byName(idOrName)
	}
	if c == nil {
		return docker.Container{}, fmt.Errorf("inspect %s: %w", idOrName, docker.ErrNotFound)
	}
	if len(c.healthSeq) > 0 {
		c.Health = c.healthSeq[0]
		if len(c.healthSeq) > 1 {
			c.healthSeq = c.healthSeq[1:]
		}
	}
	out := c.Container
	out.Labels = maps.Clone(c.Labels)
	return out, nil
}

func (f *fakeDocker) List(_ context.Context, labels map[string]string, all bool) ([]docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := slices.Sorted(maps.Keys(labels))
	var kv []string
	for _, k := range keys {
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
			if got, ok := c.Labels[k]; !ok || got != v {
				match = false
			}
		}
		if match {
			cc := c.Container
			cc.Labels = maps.Clone(c.Labels)
			out = append(out, cc)
		}
	}
	return out, nil
}

func (f *fakeDocker) Exec(_ context.Context, container string, cmd []string) (int, string, error) {
	f.mu.Lock()
	if err := f.record("Exec", container+" "+strings.Join(cmd, " ")); err != nil {
		f.mu.Unlock()
		return 0, "", err
	}
	f.execs = append(f.execs, slices.Clone(cmd))
	run := f.exec
	f.mu.Unlock()
	if run == nil {
		return 0, "", nil
	}
	return run(container, cmd)
}
