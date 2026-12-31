package main

import (
	"github.com/bigint/meridian/proto"
)

// route: while the local copy is down the remote ones that answer go first, so requests don't wait
// on a failing connect.
func (p *Proxy) route(host string) (*Route, bool) {
	var up, down []string
	if p.Remote != nil {
		up, down = p.Remote.Pick(host)
	}
	service, lease, ok := p.Table.Acquire(host)
	if !ok {
		all := append(up, down...)
		if len(all) == 0 {
			return nil, false
		}
		return &Route{Target: all[0], Rest: all[1:]}, true
	}
	local := lease.Target
	route := &Route{Service: service, Local: local}
	if len(up) > 0 && local.IsUnreachable() {
		lease.Release()
		route.Target = up[0]
		route.Rest = append(append(up[1:], local.Addr), down...)
		return route, true
	}
	route.Target = local.Addr
	route.Rest = append(up, down...)
	route.Lease = lease
	return route, true
}

// Route is where a request goes, and where it goes instead while it can't connect there.
type Route struct {
	Target string
	// The other addresses, in the order to try them.
	Rest []string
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
