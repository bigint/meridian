package network

import (
	"net/netip"

	"github.com/bigint/meridian/proto"
)

// ContainerRange is every node's containers.
const ContainerRange = proto.ContainerRange

// BuildBridge is matched by interface, not address: a privileged build can forge its source.
const BuildBridge = "meridian-build"

// PrivateRanges is every private, CGNAT and link-local address: the LAN, the private network,
// cloud metadata.
var PrivateRanges = [5]string{
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"100.64.0.0/10",
	"169.254.0.0/16",
}

// Apply writes every rule, whatever is there, so those lost to a Docker or ufw restart come back.
// It is true if the kernel also shows these rules what passes between two containers of this
// server.
func (f *Firewall) Apply(dnsBridge *string, isolation Isolation) (bool, error) {
	if err := ensureRules(f.shutdown, dnsBridge, isolation.Interface); err != nil {
		return false, err
	}
	next := f.withAdmitted(isolation)
	f.isolatedMu.Lock()
	if err := f.put(next); err != nil {
		return false, err
	}
	return filtersBridge(), nil
}

func (f *Firewall) cut(addresses []netip.Addr) {
	cut(f.shutdown, addresses)
}

func (f *Firewall) write(isolation Isolation) error {
	return isolate(f.shutdown, isolation)
}
