package network

import (
	"maps"
	"net/netip"
	"slices"
)

// buildBridge is matched by interface, not address: a privileged build can forge its source.
const buildBridge = "meridian-build"

// privateRanges is every private, CGNAT and link-local address: the LAN, the private network,
// cloud metadata.
var privateRanges = [5]string{
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"100.64.0.0/10",
	"169.254.0.0/16",
}

// Apply writes every rule, whatever is there, so those lost to a Docker or ufw restart come back.
// It is true if the kernel also shows these rules what passes between two containers of this
// server.
func (f *Firewall) Apply(dns bool, isolation Isolation) (bool, error) {
	if err := ensureRules(f.shutdown, dns, isolation.Interface); err != nil {
		return false, err
	}
	next := f.withAdmitted(isolation)
	f.isolatedMu.Lock()
	if f.isolated == nil {
		guarded, err := present(f.shutdown, "-t", "filter", "-S", forwardChain)
		if err != nil {
			f.isolatedMu.Unlock()
			return false, err
		}
		f.unguarded = f.unguarded || !guarded
	}
	unguarded := f.unguarded
	if err := f.put(next); err != nil {
		return false, err
	}
	if unguarded {
		f.cut(slices.SortedFunc(maps.Keys(next.Local), netip.Addr.Compare))
		f.unguarded = false
	}
	return filtersBridge(), nil
}
