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
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const (
	bridgeName = "com.docker.network.bridge.name"
	mtuOption  = "com.docker.network.driver.mtu"
)

// Fits inside Tailscale's and NetBird's tunnels.
const mtu = proto.MTU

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
	if !notFound(err) {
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
			mtuOption:  strconv.Itoa(int(mtu)),
		},
		IPAM: &network.IPAM{Config: []network.IPAMConfig{{Subnet: prefix}}},
	})
	// 409: made meanwhile by someone else.
	if err != nil && !conflict(err) {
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
		if config.Subnet.IsValid() {
			if first, ok := firstHost(config.Subnet.String()); ok {
				return first
			}
		}
	}
	return netip.Addr{}
}

func firstHost(subnet string) (netip.Addr, bool) {
	network, _, ok := hosts(subnet)
	if !ok {
		return netip.Addr{}, false
	}
	return addrFromBits(network + 1), true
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
	address, lengthText, found := strings.Cut(subnet, "/")
	if !found {
		return 0, 0, false
	}
	network, err := netip.ParseAddr(address)
	if err != nil || !network.Is4() {
		return 0, 0, false
	}
	length, err := strconv.ParseUint(lengthText, 10, 32)
	if err != nil || length >= 31 {
		return 0, 0, false
	}
	bytes := network.As4()
	bits := binary.BigEndian.Uint32(bytes[:])
	return bits &^ (^uint32(0) >> length), uint32(length), true
}

func addrFromBits(bits uint32) netip.Addr {
	var bytes [4]byte
	binary.BigEndian.PutUint32(bytes[:], bits)
	return netip.AddrFrom4(bytes)
}
