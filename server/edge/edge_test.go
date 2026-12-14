package edge

import (
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/servers"
)

const address = "edge.example.com"

func nameserver(t *testing.T, ipv4 string, since time.Time) servers.Server {
	t.Helper()
	s := servers.Server{ID: uuid.New(), Edge: true, Nameserver: true, NameserverSince: &since}
	if ipv4 != "" {
		ip := netip.MustParseAddr(ipv4)
		s.PublicIPv4 = &ip
	}
	return s
}

func TestNameserversNumberedBySince(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t2, t3 := t1.Add(time.Hour), t1.Add(2*time.Hour)
	second := nameserver(t, "203.0.113.2", t2)
	first := nameserver(t, "203.0.113.1", t1)
	third := nameserver(t, "203.0.113.3", t3)

	got := Nameservers([]servers.Server{second, first, third}, address)

	want := []NS{
		{Name: "ns1.edge.example.com", Server: first.ID, IPv4: *first.PublicIPv4},
		{Name: "ns2.edge.example.com", Server: second.ID, IPv4: *second.PublicIPv4},
		{Name: "ns3.edge.example.com", Server: third.ID, IPv4: *third.PublicIPv4},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d nameservers, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].Server != want[i].Server || got[i].IPv4 != want[i].IPv4 {
			t.Errorf("nameserver %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestNameserversTieBrokenByID(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := nameserver(t, "203.0.113.1", at)
	b := nameserver(t, "203.0.113.2", at)
	a.ID = uuid.MustParse("00000000-0000-0000-0000-000000000002")
	b.ID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

	got := Nameservers([]servers.Server{a, b}, address)

	if len(got) != 2 || got[0].Server != b.ID || got[1].Server != a.ID {
		t.Fatalf("got %+v, want b then a", got)
	}
}

func TestNameserversSkipNoPublicIPv4(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	without := nameserver(t, "", at)
	with := nameserver(t, "203.0.113.1", at.Add(time.Hour))

	got := Nameservers([]servers.Server{without, with}, address)

	if len(got) != 1 || got[0].Server != with.ID || got[0].Name != "ns1.edge.example.com" {
		t.Fatalf("got %+v, want only the server with a public IPv4, as ns1", got)
	}
}

func TestNameserversSkipDeleted(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	deleted := nameserver(t, "203.0.113.1", at)
	deleted.DeletedAt = &at

	if got := Nameservers([]servers.Server{deleted}, address); len(got) != 0 {
		t.Fatalf("got %+v, want none", got)
	}
}

func TestNameserversSkipNotNameserver(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	plain := nameserver(t, "203.0.113.1", at)
	plain.Nameserver = false

	if got := Nameservers([]servers.Server{plain}, address); len(got) != 0 {
		t.Fatalf("got %+v, want none", got)
	}
}

func TestNameserversKeepIPv6(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := nameserver(t, "203.0.113.1", at)
	ipv6 := netip.MustParseAddr("2001:db8::1")
	s.PublicIPv6 = &ipv6

	got := Nameservers([]servers.Server{s}, address)

	if len(got) != 1 || got[0].IPv6 == nil || *got[0].IPv6 != ipv6 {
		t.Fatalf("got %+v, want the IPv6 address kept", got)
	}
}

func TestNameserversNoneWithoutAddress(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := nameserver(t, "203.0.113.1", at)

	if got := Nameservers([]servers.Server{s}, ""); len(got) != 0 {
		t.Fatalf("got %+v, want none while no edge address is set", got)
	}
}

func TestPublicAddressRefusals(t *testing.T) {
	for _, raw := range []string{
		"10.1.2.3", "192.168.1.1", "172.16.0.1", "100.64.0.1", "127.0.0.1",
		"169.254.1.1", "0.0.0.0", "224.0.0.1", "fd00::1", "::1", "fe80::1", "not an address",
	} {
		if _, ok := PublicAddress(raw); ok {
			t.Errorf("PublicAddress(%q) accepted, want refused", raw)
		}
	}
	for _, raw := range []string{"203.0.113.7", " 135.148.225.84 ", "2001:db8::7"} {
		if _, ok := PublicAddress(raw); !ok {
			t.Errorf("PublicAddress(%q) refused, want accepted", raw)
		}
	}
}
