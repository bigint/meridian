package docker

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/bigint/meridian/proto"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const (
	bridgeName = "com.docker.network.bridge.name"
	mtuOption  = "com.docker.network.driver.mtu"
)

// EnsureNetwork makes the bridge network on subnet, or finds it made, and gives its IPv4 gateway;
// the zero Addr when it has none. Docker can't move a network, so one on another subnet is an
// error.
func (e *Engine) EnsureNetwork(ctx context.Context, name string, subnet string) (netip.Addr, error) {
	found, err := e.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err == nil {
		configs := found.Network.IPAM.Config
		var have []string
		for _, config := range configs {
			if config.Subnet.IsValid() {
				have = append(have, config.Subnet.String())
			}
		}
		if slices.Contains(have, subnet) {
			return gatewayOf(configs), nil
		}
		return netip.Addr{}, fmt.Errorf("network %s is on %s, not %s: remove it, with its containers, to move it", name, strings.Join(have, ", "), subnet)
	}
	if !IsNotFound(err) {
		return netip.Addr{}, api("inspect network "+name, err)
	}
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		return netip.Addr{}, api("create network "+name, err)
	}
	_, err = e.docker.NetworkCreate(ctx, name, client.NetworkCreateOptions{
		Driver: "bridge",
		Options: map[string]string{
			bridgeName: name,
			mtuOption:  strconv.Itoa(proto.MTU),
		},
		IPAM: &network.IPAM{Config: []network.IPAMConfig{{Subnet: prefix}}},
	})
	// 409: made meanwhile by someone else.
	if err != nil && !cerrdefs.IsConflict(err) {
		return netip.Addr{}, api("create network "+name, err)
	}
	made, err := e.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err != nil {
		return netip.Addr{}, api("inspect network "+name, err)
	}
	return gatewayOf(made.Network.IPAM.Config), nil
}

// gatewayOf is the first IPv4 gateway, or else the first host of a subnet; the zero Addr when
// there is neither.
func gatewayOf(configs []network.IPAMConfig) netip.Addr {
	for _, config := range configs {
		if config.Gateway.Is4() {
			return config.Gateway
		}
		if config.Subnet.IsValid() && config.Subnet.Addr().Is4() && config.Subnet.Bits() < 31 {
			return config.Subnet.Masked().Addr().Next()
		}
	}
	return netip.Addr{}
}

// LastHost is the proxy's address: Docker hands out the lowest free address, so this is the last
// it would pick, and it is the same each time the holder is made, so other nodes keep routing to
// and accepting requests from it.
func LastHost(subnet string) (netip.Addr, bool) {
	network, length, ok := hosts(subnet)
	if !ok {
		return netip.Addr{}, false
	}
	return addrFromBits(network | ((^uint32(0) >> length) - 1)), true
}

// hosts is the subnet's network address, as bits, and its prefix length; none for one with no
// room for hosts.
func hosts(subnet string) (uint32, uint32, bool) {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() >= 31 {
		return 0, 0, false
	}
	bytes := prefix.Masked().Addr().As4()
	return binary.BigEndian.Uint32(bytes[:]), uint32(prefix.Bits()), true
}

func addrFromBits(bits uint32) netip.Addr {
	var bytes [4]byte
	binary.BigEndian.PutUint32(bytes[:], bits)
	return netip.AddrFrom4(bytes)
}
