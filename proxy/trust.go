// Any container on the `meridian` network can reach the listeners, so only peers known by address
// are served.

package main

import (
	"net/netip"
	"sync/atomic"

	"github.com/bigint/meridian/proto"
)

// Gate is who a listener serves: other nodes' proxies (*KnownPeers), or anyone (Anyone).
type Gate interface {
	Admits(peer netip.Addr) bool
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

func (p *KnownPeers) Admits(peer netip.Addr) bool {
	_, ok := (*p.addrs.Load())[peer.Unmap()]
	return ok
}
