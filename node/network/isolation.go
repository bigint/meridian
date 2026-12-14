// Who may reach whom among containers: a container reaches its own project's, on any node, and the
// proxy.

package network

import (
	"maps"
	"net/netip"
	"slices"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Isolation is what the rules are written from; equal values write the same rules. The sets are
// maps to struct{}.
type Isolation struct {
	// This server's containers' subnet.
	Subnet *string
	Others map[string]struct{}
	// The private network's interface; none for a server alone.
	Interface *string
	Servers   map[netip.Addr]struct{}
	// This server's proxy.
	Proxies map[netip.Addr]struct{}
	// Other servers' proxies.
	Peers map[netip.Addr]struct{}
	// This server's containers, each with its project.
	Local map[netip.Addr]uuid.UUID
	// Other servers' containers, by project.
	Remote map[uuid.UUID]map[netip.Addr]struct{}
	// Visitors' ports, sent to the proxy; nil when this server takes no public traffic.
	Public *Public
}

// Public is where visitors' HTTP and HTTPS go, and whether DNS goes there too.
type Public struct {
	Proxy netip.Addr
	DNS   bool
	// Where Meridian is, sorted: the proxy fetches Let's Encrypt's challenges there, which may be
	// on the private network that containers otherwise can't open.
	Meridian []netip.AddrPort
}

func (p *Public) equal(other *Public) bool {
	if p == nil || other == nil {
		return p == nil && other == nil
	}
	return p.Proxy == other.Proxy && p.DNS == other.DNS && slices.Equal(p.Meridian, other.Meridian)
}

// left is the addresses here that, in next, are gone or belong to another project.
func (i Isolation) left(next Isolation) []netip.Addr {
	var left []netip.Addr
	for address, project := range i.Local {
		if have, ok := next.Local[address]; !ok || have != project {
			left = append(left, address)
		}
	}
	return left
}

func (i Isolation) equal(other Isolation) bool {
	if !proto.SamePtr(i.Subnet, other.Subnet) || !proto.SamePtr(i.Interface, other.Interface) {
		return false
	}
	if !i.Public.equal(other.Public) {
		return false
	}
	if !maps.Equal(i.Others, other.Others) || !maps.Equal(i.Servers, other.Servers) {
		return false
	}
	if !maps.Equal(i.Proxies, other.Proxies) || !maps.Equal(i.Peers, other.Peers) {
		return false
	}
	if !maps.Equal(i.Local, other.Local) || len(i.Remote) != len(other.Remote) {
		return false
	}
	for project, addresses := range i.Remote {
		others, ok := other.Remote[project]
		if !ok || !maps.Equal(addresses, others) {
			return false
		}
	}
	return true
}
