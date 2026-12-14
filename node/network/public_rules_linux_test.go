package network

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestPublicRulesEdge(t *testing.T) {
	private := "tailscale0"
	got := publicRules(&private, &Public{Proxy: netip.MustParseAddr("10.0.4.254")})
	want := []string{
		"-A MERIDIAN-PUBLIC -i lo -j RETURN",
		"-A MERIDIAN-PUBLIC -i meridian -j RETURN",
		"-A MERIDIAN-PUBLIC -i meridian-build -j RETURN",
		"-A MERIDIAN-PUBLIC -i docker0 -j RETURN",
		"-A MERIDIAN-PUBLIC -i br-+ -j RETURN",
		"-A MERIDIAN-PUBLIC -i tailscale0 -j RETURN",
		"-A MERIDIAN-PUBLIC -p tcp -m addrtype --dst-type LOCAL -m tcp --dport 80 -j DNAT --to-destination 10.0.4.254",
		"-A MERIDIAN-PUBLIC -p tcp -m addrtype --dst-type LOCAL -m tcp --dport 443 -j DNAT --to-destination 10.0.4.254",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPublicRulesNameserverAddsDNS(t *testing.T) {
	got := publicRules(nil, &Public{Proxy: netip.MustParseAddr("10.0.4.254"), DNS: true})
	for _, rule := range []string{
		"-A MERIDIAN-PUBLIC -p udp -m addrtype --dst-type LOCAL -m udp --dport 53 -j DNAT --to-destination 10.0.4.254",
		"-A MERIDIAN-PUBLIC -p tcp -m addrtype --dst-type LOCAL -m tcp --dport 53 -j DNAT --to-destination 10.0.4.254",
	} {
		if !slices.Contains(got, rule) {
			t.Errorf("missing %q", rule)
		}
	}
}

func TestPublicRulesNoneOffEdge(t *testing.T) {
	if got := publicRules(nil, nil); len(got) != 0 {
		t.Fatalf("got %v, want no rules off an edge", got)
	}
}

func TestForwardAcceptsOnlyDNATedVisitors(t *testing.T) {
	i := Isolation{Public: &Public{Proxy: netip.MustParseAddr("10.0.4.254")}}
	rules := i.rules(nil)
	want := "-A MERIDIAN-FORWARD -d 10.0.4.254/32 -p tcp -m tcp --dport 443 -m conntrack --ctstate DNAT -j ACCEPT"
	if !strings.Contains(rules, want) {
		t.Fatalf("rules lack %q:\n%s", want, rules)
	}
	if !strings.Contains(rules, ":MERIDIAN-PUBLIC - [0:0]") {
		t.Fatal("the public chain isn't declared, so a stale one wouldn't be flushed")
	}
}

func TestEdgeProxyReachesMeridianOnItsPortAlone(t *testing.T) {
	proxy := netip.MustParseAddr("10.0.4.254")
	private := "tailscale0"
	subnet := "10.0.4.0/22"
	i := Isolation{
		Subnet:    &subnet,
		Interface: &private,
		Proxies:   map[netip.Addr]struct{}{proxy: {}},
		Public: &Public{Proxy: proxy, Meridian: []netip.AddrPort{
			netip.MustParseAddrPort("100.100.1.28:443"),
			netip.MustParseAddrPort("[fd7a::1]:443"),
		}},
	}
	rules := i.rules(nil)
	accept := "-A MERIDIAN-FORWARD -s 10.0.4.254/32 -d 100.100.1.28/32 -p tcp -m tcp --dport 443 -j ACCEPT"
	drop := "-A MERIDIAN-FORWARD -i meridian -d 100.64.0.0/10 -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP"
	a, d := strings.Index(rules, accept), strings.Index(rules, drop)
	if a < 0 || d < 0 || a > d {
		t.Fatalf("want %q before %q:\n%s", accept, drop, rules)
	}
	if strings.Contains(rules, "fd7a") {
		t.Fatal("an IPv6 address went into IPv4 rules")
	}
	off := Isolation{Proxies: i.Proxies}
	if strings.Contains(off.rules(nil), "100.100.1.28") {
		t.Fatal("a server that takes no public traffic opened Meridian to its proxy")
	}
}

// Meridian's address is a server's too, and the servers chain, in mangle, comes before the
// forward chain: the proxy's way to Meridian must be open there as well.
func TestEdgeProxyReachesMeridianPastTheServersChain(t *testing.T) {
	proxy := netip.MustParseAddr("10.0.4.254")
	meridian := netip.MustParseAddr("100.100.1.28")
	private := "tailscale0"
	i := Isolation{
		Interface: &private,
		Servers:   map[netip.Addr]struct{}{meridian: {}},
		Proxies:   map[netip.Addr]struct{}{proxy: {}},
		Public:    &Public{Proxy: proxy, Meridian: []netip.AddrPort{netip.AddrPortFrom(meridian, 443)}},
	}
	rules := i.rules(nil)
	open := "-A MERIDIAN-PREROUTING -s 10.0.4.254/32 -d 100.100.1.28/32 -p tcp -m tcp --dport 443 -j RETURN"
	drop := "-A MERIDIAN-PREROUTING -s 10.0.0.0/8 -d 100.100.1.28/32 -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP"
	o, d := strings.Index(rules, open), strings.Index(rules, drop)
	if o < 0 || d < 0 || o > d {
		t.Fatalf("want %q before %q:\n%s", open, drop, rules)
	}
	off := Isolation{Interface: &private, Servers: i.Servers, Proxies: i.Proxies}
	if strings.Contains(off.rules(nil), "-d 100.100.1.28/32 -p tcp -m tcp --dport 443 -j RETURN") {
		t.Fatal("a server that takes no public traffic opened Meridian to its proxy")
	}
}
