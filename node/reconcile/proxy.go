// The proxy joins a holder container's network, so an upgrade runs old and new side by side at one
// address.

package reconcile

import (
	"errors"
	"net/netip"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	proxyHolderName        = "meridian-proxy-net"
	proxyHolderLabel       = "meridian.proxy.holder"
	proxyHolderStopTimeout = 5 * time.Second
	proxyStopTimeout       = 30 * time.Second
	proxyReadyTimeout      = 15 * time.Second
	proxyReadyInterval     = 500 * time.Millisecond
	// A control socket that accepts but never answers mustn't hold up the pass.
	proxyControlTimeout = 30 * time.Second
)

var proxySwap = docker.Swap{
	Name: proto.ProxyName,
	Next: "meridian-proxy-next",
	Old:  "meridian-proxy-old",
}

var (
	// errProxyCancelled is a wait for the proxy that shutdown ended.
	errProxyCancelled = errors.New("interrupted")
	errOldProxy       = errors.New("the old proxy still holds the control socket")
)

// proxySwitch is a deploy the proxy is asked for.
type proxySwitch struct {
	Service string
	// `<container>:<port>`.
	Target string
	Hosts  []string
	// Nil checks only that the target accepts connections.
	HealthPath    *string
	HealthTimeout time.Duration
}

// proxyUpgrade is how the proxy moves to its new image: Beside the old one, or in its place.
type proxyUpgrade struct {
	Old    string
	Beside bool
}

// proxyHandle is the node's hold on meridian-proxy: its container, holder and control socket.
type proxyHandle struct {
	Engine  *docker.Engine
	Image   string
	Control proto.ControlClient
	Offline *offlineState
	Address *netip.Addr
}
