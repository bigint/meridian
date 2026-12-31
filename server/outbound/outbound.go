// Package outbound keeps requests to addresses other people choose away from Meridian's own host
// and network. It judges the address a name resolved to, as it is dialled, so neither a name that
// points inside nor one that changes between two lookups gets through.
package outbound

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

const dialTimeout = 10 * time.Second

// Cloud metadata services outside the link-local range: AWS on IPv6, Alibaba and Oracle.
var metadata = []netip.Addr{
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("192.0.0.192"),
}

var (
	// Shared address space: carriers' NAT, and private networks such as Tailscale's.
	shared = netip.MustParsePrefix("100.64.0.0/10")
	// IPv4 behind NAT64: the last four bytes are the address reached.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
)

// Public is whether the address is on the internet, not this host or a private network.
func Public(address netip.Addr) bool {
	address = reached(address)
	return !forbidden(address) && !address.IsPrivate() && !shared.Contains(address)
}

// forbidden is this host, its link or a cloud's metadata: nothing Meridian asks for others is
// there.
func forbidden(address netip.Addr) bool {
	address = reached(address)
	if !address.IsValid() || address.IsUnspecified() || address.IsLoopback() || address.IsMulticast() ||
		address.IsLinkLocalUnicast() || (address.Is4() && address.As4()[0] == 0) {
		return true
	}
	for _, known := range metadata {
		if address == known {
			return true
		}
	}
	return false
}

func reached(address netip.Addr) netip.Addr {
	address = address.Unmap().WithZone("")
	if nat64.Contains(address) {
		bytes := address.As16()
		return netip.AddrFrom4([4]byte(bytes[12:]))
	}
	return address
}

type insideKey struct{}

// Inside lets requests under ctx reach host on a private network. Any other host they are sent on
// to must be on the internet.
func Inside(ctx context.Context, host string) context.Context {
	return context.WithValue(ctx, insideKey{}, strings.ToLower(host))
}

// Allowed is nil when a request under ctx may go to host at address.
func Allowed(ctx context.Context, host string, address netip.Addr) error {
	inside, _ := ctx.Value(insideKey{}).(string)
	if Public(address) || (inside != "" && strings.EqualFold(host, inside) && !forbidden(address)) {
		return nil
	}
	return refused(address)
}

func refused(address netip.Addr) error {
	return fmt.Errorf("%s isn't an address Meridian sends requests to", address)
}

// Dial is a transport's DialContext for hosts that must be on the internet, but for the one
// Inside names.
func Dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	return dial(ctx, network, address, func(to netip.Addr) error { return Allowed(ctx, host, to) })
}

// DialPrivate is Dial for hosts that may be on a private network.
func DialPrivate(ctx context.Context, network, address string) (net.Conn, error) {
	return dial(ctx, network, address, func(to netip.Addr) error {
		if forbidden(to) {
			return refused(to)
		}
		return nil
	})
}

func dial(ctx context.Context, network, address string, check func(netip.Addr) error) (net.Conn, error) {
	dialer := net.Dialer{Timeout: dialTimeout, Control: func(_, resolved string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(resolved)
		if err != nil {
			return err
		}
		return check(to.Addr())
	}}
	return dialer.DialContext(ctx, network, address)
}
