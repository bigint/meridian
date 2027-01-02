package proto

import (
	"net/netip"
	"testing"
)

func TestFromCloudflare(t *testing.T) {
	for addr, want := range map[string]bool{
		"162.158.1.2":       true,
		"2606:4700::1":      true,
		"::ffff:104.16.0.1": true,
		"203.0.113.5":       false,
		"10.0.0.1":          false,
		"2001:db8::1":       false,
	} {
		if got := FromCloudflare(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}
