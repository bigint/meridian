// Who may reach whom among containers: a container reaches its own project's, on any node, and the
// proxy.

package network

import (
	"maps"
	"net/netip"
	"slices"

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
}

// left is the addresses here that, in next, are gone or belong to another project.
func (i Isolation) left(next Isolation) []netip.Addr {
	var left []netip.Addr
	for _, address := range slices.SortedFunc(maps.Keys(i.Local), netip.Addr.Compare) {
		project, ok := next.Local[address]
		if !ok || project != i.Local[address] {
			left = append(left, address)
		}
	}
	return left
}

func (i Isolation) equal(other Isolation) bool {
	if !sameString(i.Subnet, other.Subnet) || !sameString(i.Interface, other.Interface) {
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

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// clone copies every set, so a change to the copy leaves i as it was.
func (i Isolation) clone() Isolation {
	copied := Isolation{
		Others:  maps.Clone(i.Others),
		Servers: maps.Clone(i.Servers),
		Proxies: maps.Clone(i.Proxies),
		Peers:   maps.Clone(i.Peers),
		Local:   maps.Clone(i.Local),
	}
	if i.Subnet != nil {
		subnet := *i.Subnet
		copied.Subnet = &subnet
	}
	if i.Interface != nil {
		name := *i.Interface
		copied.Interface = &name
	}
	if i.Remote != nil {
		copied.Remote = make(map[uuid.UUID]map[netip.Addr]struct{}, len(i.Remote))
		for project, addresses := range i.Remote {
			copied.Remote[project] = maps.Clone(addresses)
		}
	}
	if copied.Local == nil {
		copied.Local = map[netip.Addr]uuid.UUID{}
	}
	return copied
}
