package dns

import (
	"net/netip"
	"testing"

	mdns "github.com/miekg/dns"
)

func ask(t *testing.T, name string, qtype uint16, tb *table) (*mdns.Msg, bool) {
	t.Helper()
	query := new(mdns.Msg)
	query.SetQuestion(mdns.Fqdn(name), qtype)
	packed, err := query.Pack()
	if err != nil {
		t.Fatal(err)
	}
	answer, forward := reply(packed, tb, netip.MustParseAddr("10.0.4.10"), true)
	if answer == nil {
		return nil, forward
	}
	got := new(mdns.Msg)
	if err := got.Unpack(answer); err != nil {
		t.Fatal(err)
	}
	return got, forward
}

func TestEdgeAnswersFleetDomainWithProxy(t *testing.T) {
	proxy := netip.MustParseAddr("10.0.4.254")
	tb := &table{Edge: &proxy, Domains: map[string]struct{}{"app.example.com": {}}}
	got, _ := ask(t, "App.Example.com", mdns.TypeA, tb)
	if got == nil || len(got.Answer) != 1 || got.Answer[0].(*mdns.A).A.String() != "10.0.4.254" {
		t.Fatalf("got %v, want the proxy's address", got)
	}
	got, _ = ask(t, "app.example.com", mdns.TypeAAAA, tb)
	if got == nil || len(got.Answer) != 0 || got.Rcode != mdns.RcodeSuccess {
		t.Fatalf("AAAA: got %v, want an empty answer", got)
	}
}

func TestOtherNamesForwarded(t *testing.T) {
	proxy := netip.MustParseAddr("10.0.4.254")
	tb := &table{Edge: &proxy, Domains: map[string]struct{}{"app.example.com": {}}}
	if got, forward := ask(t, "example.org", mdns.TypeA, tb); got != nil || !forward {
		t.Fatalf("got %v forward %v, want it forwarded", got, forward)
	}
	if got, forward := ask(t, "app.example.com", mdns.TypeA, &table{}); got != nil || !forward {
		t.Fatalf("off an edge: got %v forward %v, want it forwarded", got, forward)
	}
}
