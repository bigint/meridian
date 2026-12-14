// Any container on the `meridian` network can reach the listeners, so only peers known by address
// are served.

package main

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	// connectorMaxAge: a replaced connector's old address may go to another container, so it is
	// known only this long without a lookup that finds it.
	connectorMaxAge = 5 * time.Second
	// lookupMinInterval: so connections from other containers can't keep the resolver busy.
	lookupMinInterval = 1 * time.Second
	lookupTimeout     = 2 * time.Second
	// connectorKeptUnseen: Docker's resolver fails for moments at a time, and a connector turned
	// away serves no one; but a removed connector is not found either, and its address may soon be
	// another container's.
	connectorKeptUnseen = 15 * time.Second
)

// Gate is who a listener serves: the tunnel's connector (*Connector) or other nodes' proxies
// (*KnownPeers).
type Gate interface {
	Admits(peer netip.Addr) bool
}

// Connector is the tunnel's connector, known by looking up its name: two addresses while
// meridian-node replaces one.
type Connector struct {
	mu       sync.Mutex
	resolved resolved
}

// resolved is what the lookups of the connector's name found.
type resolved struct {
	addrs []netip.Addr
	// Zero when never.
	at      time.Time
	foundAt time.Time
}

// learn: a failed lookup (found false) says nothing of where the connector is.
func (r *resolved) learn(looked []netip.Addr, found bool, now time.Time) {
	switch {
	case found:
		r.addrs = looked
		r.foundAt = now
	case r.foundAt.IsZero() || now.Sub(r.foundAt) > connectorKeptUnseen:
		r.addrs = nil
	}
	r.at = now
}

// known is the answer without a lookup; ok is false when one is due.
func (r *resolved) known(peer netip.Addr, now time.Time) (admitted, ok bool) {
	// From when it was last found: a failed lookup since says nothing new.
	if !r.foundAt.IsZero() && now.Sub(r.foundAt) < connectorMaxAge && slices.Contains(r.addrs, peer) {
		return true, true
	}
	// Too soon for another lookup: what the last one left stands, kept addresses included.
	if !r.at.IsZero() && now.Sub(r.at) < lookupMinInterval {
		return slices.Contains(r.addrs, peer), true
	}
	return false, false
}

func (c *Connector) Admits(peer netip.Addr) bool {
	peer = peer.Unmap()
	c.mu.Lock()
	defer c.mu.Unlock()
	if admitted, ok := c.resolved.known(peer, time.Now()); ok {
		return admitted
	}
	looked, err := lookup(proto.ConnectorName)
	c.resolved.learn(looked, err == nil, time.Now())
	return slices.Contains(c.resolved.addrs, peer)
}

// KnownPeers are other nodes' proxies. A fresh proxy admits none until meridian-node sets them,
// right after making it.
type KnownPeers struct {
	addrs atomic.Pointer[map[netip.Addr]struct{}]
}

func newKnownPeers(saved proto.Peers) *KnownPeers {
	peers := &KnownPeers{}
	peers.Set(saved)
	return peers
}

func (p *KnownPeers) Set(peers proto.Peers) {
	addrs := make(map[netip.Addr]struct{}, len(peers))
	for _, addr := range peers {
		addrs[addr.Unmap()] = struct{}{}
	}
	p.addrs.Store(&addrs)
}

func (p *KnownPeers) Get() proto.Peers {
	addrs := *p.addrs.Load()
	peers := make(proto.Peers, 0, len(addrs))
	for addr := range addrs {
		peers = append(peers, addr)
	}
	slices.SortFunc(peers, func(a, b netip.Addr) int { return a.Compare(b) })
	return peers
}

func (p *KnownPeers) Admits(peer netip.Addr) bool {
	_, ok := (*p.addrs.Load())[peer.Unmap()]
	return ok
}

func lookup(host string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	addrs := make([]netip.Addr, 0, len(found))
	for _, addr := range found {
		addrs = append(addrs, addr.Unmap())
	}
	return addrs, nil
}
