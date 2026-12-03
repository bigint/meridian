package router

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"
)

// Remote is where hosts served on other nodes go: each one's Torii, at its
// mesh listener. Every node runs a connector of one shared Cloudflare
// Tunnel, so a request can reach any node; one whose service runs elsewhere
// is sent on over the mesh. It is replaced as a whole.
type Remote struct {
	mu    sync.RWMutex
	hosts map[string][]string // normalized host -> addresses
	next  atomic.Uint64
}

// NewRemote returns an empty Remote.
func NewRemote() *Remote { return &Remote{hosts: map[string][]string{}} }

// Set replaces every route: host to the addresses that serve it.
func (r *Remote) Set(routes map[string][]string) {
	hosts := make(map[string][]string, len(routes))
	for h, addrs := range routes {
		h = NormalizeHost(h)
		if h == "" || len(addrs) == 0 {
			continue
		}
		hosts[h] = slices.Clone(addrs)
	}
	r.mu.Lock()
	r.hosts = hosts
	r.mu.Unlock()
}

// Routes is every route, a copy.
func (r *Remote) Routes() map[string][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string][]string, len(r.hosts))
	for h, addrs := range r.hosts {
		out[h] = slices.Clone(addrs)
	}
	return out
}

// Hosts is the routed hosts, sorted.
func (r *Remote) Hosts() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.hosts))
}

// Pick is one address for host, in turn.
func (r *Remote) Pick(host string) (string, bool) {
	r.mu.RLock()
	addrs := r.hosts[NormalizeHost(host)]
	r.mu.RUnlock()
	if len(addrs) == 0 {
		return "", false
	}
	return addrs[r.next.Add(1)%uint64(len(addrs))], true
}
