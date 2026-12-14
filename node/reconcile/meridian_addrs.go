package reconcile

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// How long a lookup of Meridian's address stands; a failed one keeps the last.
const meridianLookupEvery = 5 * time.Minute

type lookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)

// meridianAddrs is where Meridian's URL leads: its host's IPv4 addresses with the URL's port,
// sorted.
func meridianAddrs(ctx context.Context, raw string, lookup lookupIP) ([]netip.AddrPort, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	port := uint16(443)
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return nil, err
		}
		port = uint16(n)
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		addrs, err = lookup(ctx, "ip4", host)
		if err != nil {
			return nil, err
		}
	}
	out := []netip.AddrPort{}
	for _, addr := range addrs {
		if addr = addr.Unmap(); addr.Is4() {
			out = append(out, netip.AddrPortFrom(addr, port))
		}
	}
	slices.SortFunc(out, func(a, b netip.AddrPort) int { return a.Compare(b) })
	return slices.Compact(out), nil
}

// MeridianAddrs is where Meridian is, looked up at most every few minutes.
func (n *node) MeridianAddrs() []netip.AddrPort {
	if n.MeridianURL == "" {
		return nil
	}
	if !n.MeridianLookedUp.IsZero() && time.Since(n.MeridianLookedUp) < meridianLookupEvery {
		return n.MeridianAt
	}
	ctx, cancel := context.WithTimeout(n.Shutdown, 3*time.Second)
	defer cancel()
	addrs, err := meridianAddrs(ctx, n.MeridianURL, net.DefaultResolver.LookupNetIP)
	n.MeridianLookedUp = time.Now()
	if err != nil {
		slog.Warn("look up Meridian's address: " + err.Error())
		return n.MeridianAt
	}
	n.MeridianAt = addrs
	return addrs
}
