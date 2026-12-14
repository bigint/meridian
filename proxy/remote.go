package main

import (
	"slices"
	"sync/atomic"

	"github.com/bigint/meridian/proto"
)

// Remote holds other nodes' copies of services, by host.
type Remote struct {
	routes atomic.Pointer[proto.Routes]
	next   atomic.Uint64
}

func newRemote() *Remote {
	remote := &Remote{}
	empty := proto.Routes{}
	remote.routes.Store(&empty)
	return remote
}

func (r *Remote) Set(routes proto.Routes) {
	normalized := make(proto.Routes, len(routes))
	for host, addrs := range routes {
		normalized[normalizeHost(host)] = addrs
	}
	r.routes.Store(&normalized)
}

func (r *Remote) Routes() proto.Routes {
	routes := *r.routes.Load()
	out := make(proto.Routes, len(routes))
	for host, addrs := range routes {
		out[host] = slices.Clone(addrs)
	}
	return out
}

// Pick takes each address in turn, with the next one to fail over to ("" when there is none).
func (r *Remote) Pick(host string) (addr, next string, ok bool) {
	addrs := (*r.routes.Load())[normalizeHost(host)]
	if len(addrs) == 0 {
		return "", "", false
	}
	turn := r.next.Add(1) - 1
	index := int(turn % uint64(len(addrs)))
	if len(addrs) > 1 {
		next = addrs[(index+1)%len(addrs)]
	}
	return addrs[index], next, true
}
