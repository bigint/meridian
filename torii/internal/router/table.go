// Package router holds Torii's routing table and reverse proxy.
package router

import (
	"context"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bigint/meridian/torii/internal/service"
)

// Service is one routed application; see the service package.
type Service = service.Service

// Target is one backend address. It counts in-flight requests so a swapped
// out target can be drained.
type Target struct {
	Addr string

	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n drops to zero; nil when nobody waits
}

// Acquire marks a request as in flight. Call the returned func once the
// response has been fully written; calling it again is harmless.
func (t *Target) Acquire() (release func()) {
	t.mu.Lock()
	t.n++
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.n--
			if t.n == 0 && t.idle != nil {
				close(t.idle)
				t.idle = nil
			}
		})
	}
}

// Drain waits until no request holds the target, or ctx ends.
func (t *Target) Drain(ctx context.Context) error {
	t.mu.Lock()
	if t.n == 0 {
		t.mu.Unlock()
		return nil
	}
	if t.idle == nil {
		t.idle = make(chan struct{})
	}
	ch := t.idle
	t.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type entry struct {
	svc    Service
	target *Target
}

type snapshot struct {
	hosts    map[string]string // normalised host -> service name
	services map[string]entry
}

// Table maps hosts to services and their current target. Readers are
// lock-free; writers publish a new immutable snapshot.
type Table struct {
	mu   sync.Mutex
	snap atomic.Pointer[snapshot]
}

// NewTable returns an empty table.
func NewTable() *Table {
	t := &Table{}
	t.snap.Store(&snapshot{hosts: map[string]string{}, services: map[string]entry{}})
	return t
}

// NormalizeHost lowercases host and strips any port.
func NormalizeHost(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

// Lookup finds the service for host (port ignored, case-insensitive).
func (t *Table) Lookup(host string) (Service, *Target, bool) {
	s := t.snap.Load()
	name, ok := s.hosts[NormalizeHost(host)]
	if !ok {
		return Service{}, nil, false
	}
	e := s.services[name]
	return e.svc, e.target, true
}

// Acquire looks up host and returns its target already acquired. It
// re-checks the table after acquiring, so a Swap that published between the
// lookup and the acquire is noticed and the lookup retried; with Swap storing
// its snapshot before Drain runs, a drained target is never handed out.
func (t *Table) Acquire(host string) (svc Service, target *Target, release func(), ok bool) {
	name := ""
	for {
		s := t.snap.Load()
		var found bool
		if name, found = s.hosts[NormalizeHost(host)]; !found {
			return Service{}, nil, nil, false
		}
		e := s.services[name]
		release = e.target.Acquire()
		if cur, still := t.snap.Load().services[name]; still && cur.target == e.target {
			return e.svc, e.target, release, true
		}
		release()
	}
}

func clone(s *snapshot) *snapshot {
	n := &snapshot{
		hosts:    make(map[string]string, len(s.hosts)),
		services: make(map[string]entry, len(s.services)),
	}
	for k, v := range s.hosts {
		n.hosts[k] = v
	}
	for k, v := range s.services {
		n.services[k] = v
	}
	return n
}

// Swap installs s as the service of its name with a fresh target and returns
// the previous target (nil if the service is new). Hosts of s that belonged to
// another service move to s.
func (t *Table) Swap(s Service) (old *Target) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := clone(t.snap.Load())

	s.Hosts = normalizeHosts(s.Hosts)
	if prev, ok := n.services[s.Name]; ok {
		old = prev.target
		for _, h := range prev.svc.Hosts {
			if n.hosts[h] == s.Name {
				delete(n.hosts, h)
			}
		}
	}
	for _, h := range s.Hosts {
		if owner, ok := n.hosts[h]; ok && owner != s.Name {
			e := n.services[owner]
			e.svc.Hosts = without(e.svc.Hosts, h)
			n.services[owner] = e
		}
		n.hosts[h] = s.Name
	}
	n.services[s.Name] = entry{svc: s, target: &Target{Addr: s.Target}}
	t.snap.Store(n)
	return old
}

// Remove deletes a service and returns its target.
func (t *Table) Remove(name string) (old *Target, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := clone(t.snap.Load())
	e, ok := n.services[name]
	if !ok {
		return nil, false
	}
	for _, h := range e.svc.Hosts {
		if n.hosts[h] == name {
			delete(n.hosts, h)
		}
	}
	delete(n.services, name)
	t.snap.Store(n)
	return e.target, true
}

// Services lists the services sorted by name.
func (t *Table) Services() []Service {
	s := t.snap.Load()
	out := make([]Service, 0, len(s.services))
	for _, e := range s.services {
		out = append(out, e.svc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// TLSHosts lists the hosts of services with TLS enabled, sorted.
func (t *Table) TLSHosts() []string {
	var out []string
	for _, s := range t.Services() {
		if s.TLS {
			out = append(out, s.Hosts...)
		}
	}
	sort.Strings(out)
	return out
}

func normalizeHosts(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	seen := map[string]bool{}
	for _, h := range hosts {
		h = NormalizeHost(h)
		if h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

func without(hosts []string, h string) []string {
	out := make([]string, 0, len(hosts))
	for _, x := range hosts {
		if x != h {
			out = append(out, x)
		}
	}
	return out
}
