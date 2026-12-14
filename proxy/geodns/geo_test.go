package geodns

import (
	"net/netip"
	"os"
	"testing"
)

func TestMissingDatabasePlacesNothing(t *testing.T) {
	loc, err := OpenLocator(t.TempDir() + "/none.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := loc.Locate(netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("placed an address without a database")
	}
}

// TestRealDatabase reads DB-IP's file when MERIDIAN_GEOIP names it.
func TestRealDatabase(t *testing.T) {
	path := os.Getenv("MERIDIAN_GEOIP")
	if path == "" {
		t.Skip("MERIDIAN_GEOIP isn't set")
	}
	loc, err := OpenLocator(path)
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string][2]float64{
		"49.204.0.1":        countryCentres["IN"],
		"81.2.69.142":       countryCentres["GB"],
		"2a03:2880:f12f::1": countryCentres["IE"],
		"::ffff:49.204.0.1": countryCentres["IN"],
	} {
		lat, lon, ok := loc.Locate(netip.MustParseAddr(addr))
		if !ok || lat != want[0] || lon != want[1] {
			t.Errorf("%s: got %v,%v,%v; want %v", addr, lat, lon, ok, want)
		}
	}
	if _, _, ok := loc.Locate(netip.MustParseAddr("10.0.0.1")); ok {
		t.Error("placed a private address")
	}
}
