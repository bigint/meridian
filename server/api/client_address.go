package api

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/outbound"
)

// clientAddress is who sent the request, the zero Addr when that can't be told. Meridian is
// published on 127.0.0.1 only, behind the operator's proxy or tunnel, so its connections all come
// from Docker's gateway and the proxy's X-Forwarded-For has to say. Its last entry is the one the
// proxy added itself; the rest is what the client claimed. When that is Cloudflare, in front of the
// proxy, Cloudflare's own header says. An address that isn't on the internet may be another proxy
// everyone comes through, so it doesn't count.
func clientAddress(r *http.Request) netip.Addr {
	said := r.RemoteAddr
	if port, err := netip.ParseAddrPort(said); err == nil {
		said = port.Addr().String()
	}
	if entries := r.Header.Values("X-Forwarded-For"); len(entries) > 0 {
		last := entries[len(entries)-1]
		said = last[strings.LastIndex(last, ",")+1:]
	}
	address, err := netip.ParseAddr(strings.TrimSpace(said))
	if err == nil && proto.FromCloudflare(address) {
		address, err = netip.ParseAddr(r.Header.Get("Cf-Connecting-Ip"))
	}
	if err != nil || !outbound.Public(address) {
		return netip.Addr{}
	}
	return address.Unmap().WithZone("")
}
