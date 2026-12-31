package main

import (
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
)

// Remote holds other nodes' copies of services, by host.
type Remote struct {
	routes atomic.Pointer[proto.Routes]
	next   atomic.Uint64
	// Until when each address is asked last. Never changed once published: a change makes a new
	// one, as most requests only find it empty.
	avoided atomic.Pointer[map[avoid]time.Time]
	marking sync.Mutex
}

// avoid is an address to ask last: for every host when its node can't be reached, or for the one
// host its node doesn't serve.
type avoid struct {
	Addr string
	// "" for every host.
	Host string
}

func newRemote() *Remote {
	remote := &Remote{}
	remote.routes.Store(&proto.Routes{})
	remote.avoided.Store(&map[avoid]time.Time{})
	return remote
}

func (r *Remote) Set(routes proto.Routes) {
	normalized := make(proto.Routes, len(routes))
	for host, addrs := range routes {
		normalized[normalizeHost(host)] = addrs
	}
	r.routes.Store(&normalized)
}

// Pick is every address of the host's, in the order to try them, each first in its turn; those that
// lately failed come apart, to be asked last.
func (r *Remote) Pick(host string) (up, down []string) {
	host = normalizeHost(host)
	addrs := (*r.routes.Load())[host]
	if len(addrs) == 0 {
		return nil, nil
	}
	turn := int((r.next.Add(1) - 1) % uint64(len(addrs)))
	avoided := *r.avoided.Load()
	for n := range addrs {
		addr := addrs[(turn+n)%len(addrs)]
		if len(avoided) > 0 && (isAvoided(avoided, avoid{Addr: addr}) || isAvoided(avoided, avoid{addr, host})) {
			down = append(down, addr)
		} else {
			up = append(up, addr)
		}
	}
	return up, down
}

func isAvoided(avoided map[avoid]time.Time, one avoid) bool {
	until, ok := avoided[one]
	return ok && time.Now().Before(until)
}

// Unreachable: a connect to addr failed.
func (r *Remote) Unreachable(addr string) {
	r.mark(avoid{Addr: addr})
}

// Unserved: the node at addr doesn't serve the host, though the routes still say it does.
func (r *Remote) Unserved(host, addr string) {
	r.mark(avoid{addr, normalizeHost(host)})
}

func (r *Remote) Reached(addr string) {
	if _, ok := (*r.avoided.Load())[avoid{Addr: addr}]; !ok {
		return
	}
	r.change(func(avoided map[avoid]time.Time) { delete(avoided, avoid{Addr: addr}) })
}

func (r *Remote) mark(one avoid) {
	r.change(func(avoided map[avoid]time.Time) { avoided[one] = time.Now().Add(unreachableFor) })
}

// change also drops the marks that ran out, so they don't pile up.
func (r *Remote) change(change func(map[avoid]time.Time)) {
	r.marking.Lock()
	defer r.marking.Unlock()
	next := maps.Clone(*r.avoided.Load())
	now := time.Now()
	maps.DeleteFunc(next, func(_ avoid, until time.Time) bool { return !now.Before(until) })
	change(next)
	r.avoided.Store(&next)
}
