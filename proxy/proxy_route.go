package main

import (
	"github.com/bigint/meridian/proto"
)

// route: while the local copy is down the remote one goes first, so requests don't wait on a
// failing connect.
func (p *Proxy) route(host string) (*Route, bool) {
	if service, lease, ok := p.Table.Acquire(host); ok {
		local := lease.Target
		remote := ""
		if p.Remote != nil {
			remote, _, _ = p.Remote.Pick(host)
		}
		route := &Route{Service: service, Local: local}
		if remote != "" && local.IsUnreachable() {
			lease.Release()
			route.Target = remote
			route.Fallback = local.Addr
			return route, true
		}
		route.Target = local.Addr
		route.Fallback = remote
		route.Lease = lease
		return route, true
	}
	if p.Remote == nil {
		return nil, false
	}
	target, fallback, ok := p.Remote.Pick(host)
	if !ok {
		return nil, false
	}
	return &Route{Target: target, Fallback: fallback}, true
}

// Route is where a request goes, and where it goes instead if it can't connect there.
type Route struct {
	Target string
	// "" when there is none.
	Fallback string
	// Nil for a host only another node serves.
	Service *proto.Service
	Local   *Target
	// Nil for another node's copy: that node's proxy drains its own.
	Lease *Lease
}

// LocalAt is this node's own copy, when it is at addr.
func (r *Route) LocalAt(addr string) *Target {
	if r.Local == nil || r.Local.Addr != addr {
		return nil
	}
	return r.Local
}

// LoggedService: the other node's proxy logs it under the service's own name.
func (r *Route) LoggedService() string {
	if r.LocalAt(r.Target) != nil {
		return r.ServiceName()
	}
	return proto.RemoteService
}

func (r *Route) ServiceName() string {
	if r.Service == nil {
		return proto.RemoteService
	}
	return r.Service.Name
}
