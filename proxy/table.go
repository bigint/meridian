// Readers never lock: each change publishes a new snapshot, so no request sees half a change.

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
)

// normalizeHost is host without its port or brackets, in lower case.
func normalizeHost(host string) string {
	return strings.ToLower(hostOnly(host))
}

func hostOnly(host string) string {
	host = withoutPort(host)
	host = strings.TrimPrefix(host, "[")
	return strings.TrimSuffix(host, "]")
}

// withoutPort keeps a bare IPv6 address whole: it has several colons and no port.
func withoutPort(host string) string {
	if rest, ok := strings.CutPrefix(host, "["); ok {
		end := strings.Index(rest, "]:")
		if end < 0 {
			return host
		}
		return rest[:end]
	}
	name, port, found := strings.Cut(host, ":")
	if found && !strings.Contains(port, ":") {
		return name
	}
	return host
}

// normalizeHosts normalizes each host and drops empty and repeated ones.
func normalizeHosts(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = normalizeHost(host)
		if host != "" && !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out
}

// unreachableFor is how long after a failed connect a target counts as down; meanwhile its
// requests try another node's copy first.
const unreachableFor = 10 * time.Second

// Target is a service's container on this node, with the requests in flight to it.
type Target struct {
	Addr     string
	inFlight atomic.Int64
	// idle gets a token whenever the last lease is let go.
	idle chan struct{}
	made time.Time
	// Milliseconds after made; 0 while reachable.
	downUntil atomic.Uint64
}

func newTarget(addr string) *Target {
	return &Target{
		Addr: addr,
		idle: make(chan struct{}, 1),
		made: time.Now(),
	}
}

func (t *Target) IsUnreachable() bool {
	until := t.downUntil.Load()
	return until != 0 && t.ageMs() < until
}

func (t *Target) Unreachable() {
	t.downUntil.Store(t.ageMs() + uint64(unreachableFor.Milliseconds()))
}

func (t *Target) Reached() {
	// Read first: most requests find nothing to clear and leave the shared cache line alone.
	if t.downUntil.Load() != 0 {
		t.downUntil.Store(0)
	}
}

func (t *Target) ageMs() uint64 {
	return uint64(time.Since(t.made).Milliseconds())
}

func (t *Target) lease() *Lease {
	t.inFlight.Add(1)
	return &Lease{Target: t}
}

// Drain waits until no request holds a lease on t, or timeout passes, or ctx ends (then it
// returns nil: nobody waits for the answer).
func (t *Target) Drain(ctx context.Context, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		// Pairs with the reread in Table.Acquire: we see its lease, or it sees this target gone.
		// A lease let go after this read leaves a token in idle, so it isn't missed.
		if t.inFlight.Load() == 0 {
			return nil
		}
		select {
		case <-t.idle:
		case <-timer.C:
			return &DrainError{InFlight: t.inFlight.Load(), Timeout: timeout}
		case <-ctx.Done():
			return nil
		}
	}
}

// DrainError is a drain that timed out: stopping the old container is the caller's job either
// way.
type DrainError struct {
	InFlight int64
	Timeout  time.Duration
}

func (e *DrainError) Error() string {
	return fmt.Sprintf("%d request(s) still in flight after %s", e.InFlight, e.Timeout)
}

// Lease keeps a target busy until Release.
type Lease struct {
	Target   *Target
	released atomic.Bool
}

// Release lets the target go; only the first call counts.
func (l *Lease) Release() {
	if l == nil || l.released.Swap(true) {
		return
	}
	if l.Target.inFlight.Add(-1) == 0 {
		select {
		case l.Target.idle <- struct{}{}:
		default:
		}
	}
}

type tableEntry struct {
	// Never changed once published: a change makes a new one.
	Service *proto.Service
	Target  *Target
}

// tableSnapshot is the table as of one change: services by name, and each host's service.
type tableSnapshot struct {
	Hosts    map[string]string
	Services map[string]tableEntry
}

func (s *tableSnapshot) clone() *tableSnapshot {
	return &tableSnapshot{
		Hosts:    maps.Clone(s.Hosts),
		Services: maps.Clone(s.Services),
	}
}

// Table is this node's services and the hosts they serve.
type Table struct {
	snapshot atomic.Pointer[tableSnapshot]
	// Serializes writers; readers only load the snapshot.
	write sync.Mutex
}

func newTable() *Table {
	table := &Table{}
	table.snapshot.Store(&tableSnapshot{
		Hosts:    map[string]string{},
		Services: map[string]tableEntry{},
	})
	return table
}

// Acquire never hands out a replaced target: the table is reread after leasing and the lookup
// retried.
func (t *Table) Acquire(host string) (*proto.Service, *Lease, bool) {
	host = normalizeHost(host)
	for {
		snapshot := t.snapshot.Load()
		name, ok := snapshot.Hosts[host]
		if !ok {
			return nil, nil, false
		}
		entry, ok := snapshot.Services[name]
		if !ok {
			return nil, nil, false
		}
		lease := entry.Target.lease()
		// Pairs with the count read in Target.Drain.
		current, ok := t.snapshot.Load().Services[name]
		if ok && current.Target == entry.Target {
			return entry.Service, lease, true
		}
		lease.Release()
	}
}

// Swap moves hosts that belonged to another service to this one, and is the old target, if any.
func (t *Table) Swap(service proto.Service) *Target {
	t.write.Lock()
	defer t.write.Unlock()
	next := t.snapshot.Load().clone()

	service.Hosts = normalizeHosts(service.Hosts)
	var old *Target
	if previous, ok := next.Services[service.Name]; ok {
		for _, host := range previous.Service.Hosts {
			if next.Hosts[host] == service.Name {
				delete(next.Hosts, host)
			}
		}
		old = previous.Target
	}
	for _, host := range service.Hosts {
		owner, had := next.Hosts[host]
		next.Hosts[host] = service.Name
		if !had || owner == service.Name {
			continue
		}
		entry, ok := next.Services[owner]
		if !ok {
			continue
		}
		changed := *entry.Service
		changed.Hosts = slices.DeleteFunc(slices.Clone(changed.Hosts), func(h string) bool { return h == host })
		entry.Service = &changed
		next.Services[owner] = entry
	}
	next.Services[service.Name] = tableEntry{
		Service: &service,
		Target:  newTarget(service.Target),
	}

	t.snapshot.Store(next)
	return old
}

// Remove is the removed service's target, if there was one.
func (t *Table) Remove(name string) *Target {
	t.write.Lock()
	defer t.write.Unlock()
	next := t.snapshot.Load().clone()

	entry, ok := next.Services[name]
	if !ok {
		return nil
	}
	delete(next.Services, name)
	for _, host := range entry.Service.Hosts {
		if next.Hosts[host] == name {
			delete(next.Hosts, host)
		}
	}

	t.snapshot.Store(next)
	return entry.Target
}

func (t *Table) Services() []proto.Service {
	snapshot := t.snapshot.Load()
	out := make([]proto.Service, 0, len(snapshot.Services))
	for _, entry := range snapshot.Services {
		service := *entry.Service
		service.Hosts = slices.Clone(service.Hosts)
		out = append(out, service)
	}
	slices.SortFunc(out, func(a, b proto.Service) int { return strings.Compare(a.Name, b.Name) })
	return out
}
