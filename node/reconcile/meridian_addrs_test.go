package reconcile

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
)

func TestMeridianAddrs(t *testing.T) {
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip4" || host != "meridian.example.ts.net" {
			return nil, errors.New("unexpected lookup")
		}
		return []netip.Addr{netip.MustParseAddr("100.100.1.28"), netip.MustParseAddr("::ffff:100.100.1.27")}, nil
	}
	for raw, want := range map[string][]string{
		"https://meridian.example.ts.net":      {"100.100.1.27:443", "100.100.1.28:443"},
		"http://meridian.example.ts.net":       {"100.100.1.27:80", "100.100.1.28:80"},
		"https://meridian.example.ts.net:8443": {"100.100.1.27:8443", "100.100.1.28:8443"},
		"http://10.1.2.3:8080":                 {"10.1.2.3:8080"},
	} {
		got, err := meridianAddrs(context.Background(), raw, lookup)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		var shown []string
		for _, a := range got {
			shown = append(shown, a.String())
		}
		if !slices.Equal(shown, want) {
			t.Errorf("%s: got %v, want %v", raw, shown, want)
		}
	}
}
