package reconcile

import (
	"encoding/json/v2"
	"net/netip"
	"strconv"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

var proxyBinds = []string{
	"meridian_proxy_state:/var/lib/meridian-proxy",
	"meridian_proxy_run:/run/meridian-proxy",
}

// proxyMemoryMax fits the visitors' connections the proxy takes at most, 10,000 at up to some
// 100 KB each, twice over, as Go's collector lets garbage grow to as much again.
const proxyMemoryMax int64 = 2 << 30

// proxyMemory is the most the proxy may use: a flood of visitors then costs the server its proxy
// for a moment, never its apps. At most half the server's; hostMemory is 0 when unknown.
func proxyMemory(hostMemory int64) int64 {
	if hostMemory == 0 {
		return proxyMemoryMax
	}
	return min(proxyMemoryMax, hostMemory/2)
}

// proxySpec has no published ports: visitors reach it through the firewall's DNAT, other nodes
// over the private network.
func proxySpec(image string, holder string, instance string, hostMemory int64) docker.Spec {
	stopTimeout := proto.StopTimeout
	memory := proxyMemory(hostMemory)
	return docker.Spec{
		Image: image,
		Env: []string{
			proto.InstanceEnv + "=" + instance,
			// Go collects harder as it nears this, before Docker's limit would end the proxy.
			"GOMEMLIMIT=" + strconv.FormatInt(memory/10*9, 10),
		},
		// The agent tells the proxy apart by this label.
		Labels:      map[string]string{proto.ProxyLabel: "1"},
		Binds:       proxyBinds,
		Network:     "container:" + holder,
		Restart:     docker.Restart{Policy: docker.RestartUnlessStopped},
		StopTimeout: &stopTimeout,
		Limits:      docker.Limits{Memory: &memory},
		Healthcheck: true,
	}
}

// proxyHolderSpec leaves the image out of the hash: the holder never needs another.
func proxyHolderSpec(image string, address *netip.Addr) docker.Spec {
	stopTimeout := proxyHolderStopTimeout
	spec := docker.Spec{
		Image:   image,
		Cmd:     []string{"hold"},
		Network: network.Network,
		Address: address,
		Aliases: []string{proto.ProxyName},
		Restart: docker.Restart{Policy: docker.RestartUnlessStopped},
		// The proxy's network, which it shares. Under load a pooled connection to a backend or
		// another node's proxy can idle out while new ones open, and each close holds its port in
		// TIME_WAIT for 60 s: without reuse the ports run out and every request to that backend fails.
		Sysctls: map[string]string{"net.ipv4.tcp_tw_reuse": "1"},
		// The image's health check is the proxy's, which the holder doesn't run.
		StopTimeout: &stopTimeout,
		Healthcheck: false,
	}
	// Each node makes its holder again only when one of these changes.
	identity := struct {
		Cmd     []string
		Network string
		Address *netip.Addr
		Aliases []string
		Restart docker.Restart
		Sysctls map[string]string
	}{spec.Cmd, spec.Network, spec.Address, spec.Aliases, spec.Restart, spec.Sysctls}
	// Strings, addresses and maps of strings always encode.
	made, _ := json.Marshal(identity, json.Deterministic(true))
	spec.Labels = map[string]string{proxyHolderLabel: proto.SHA256Hex(made)[:32]}
	return spec
}
