package geodns

import (
	"net"
	"net/netip"
	"testing"

	mdns "github.com/miekg/dns"

	"github.com/bigint/meridian/proto"
)

var (
	london    = proto.NameserverEdge{IPv4: netip.MustParseAddr("203.0.113.10"), Latitude: 51.51, Longitude: -0.13, Units: 5}
	singapore = proto.NameserverEdge{IPv4: netip.MustParseAddr("203.0.113.20"), Latitude: 1.35, Longitude: 103.82, Units: 3}
	ashburn   = proto.NameserverEdge{IPv4: netip.MustParseAddr("203.0.113.30"), Latitude: 39.04, Longitude: -77.49, Units: 9}
	bengaluru = proto.NameserverEdge{IPv4: netip.MustParseAddr("203.0.113.40"), Latitude: 12.97, Longitude: 77.59, Units: 1}
)

// fakeLocator places addresses by a table.
type fakeLocator map[netip.Addr][2]float64

func (f fakeLocator) Country(netip.Addr) (string, bool) { return "", false }

func (f fakeLocator) Locate(addr netip.Addr) (float64, float64, bool) {
	place, ok := f[addr]
	return place[0], place[1], ok
}

var (
	indianResolver = netip.MustParseAddr("49.204.0.1")
	ukResolver     = netip.MustParseAddr("81.2.69.1")
	unplaced       = netip.MustParseAddr("192.0.2.200")
)

var places = fakeLocator{
	indianResolver:                    {22.0, 79.0},
	netip.MustParseAddr("49.204.0.0"): {22.0, 79.0},
	ukResolver:                        {52.5, -1.5},
	netip.MustParseAddr("81.2.69.0"):  {52.5, -1.5},
	netip.MustParseAddr("2001:db8::"): {37.5, -92.0},
}

func zone() *proto.Nameserver {
	ns2v6 := netip.MustParseAddr("2001:db8::2")
	return &proto.Nameserver{
		Zone: "edge.example.com",
		Names: []proto.NameserverName{
			{Name: "ns1.edge.example.com", IPv4: netip.MustParseAddr("203.0.113.10")},
			{Name: "ns2.edge.example.com", IPv4: netip.MustParseAddr("203.0.113.20"), IPv6: &ns2v6},
		},
		Edges:  []proto.NameserverEdge{london, singapore, ashburn, bengaluru},
		Serial: 1_800_000_000,
	}
}

func ask(t *testing.T, name string, qtype uint16, client netip.Addr, ecs *netip.Prefix, ns *proto.Nameserver) *mdns.Msg {
	t.Helper()
	q := new(mdns.Msg)
	q.SetQuestion(name, qtype)
	if ecs != nil {
		opt := &mdns.OPT{Hdr: mdns.RR_Header{Name: ".", Rrtype: mdns.TypeOPT}}
		opt.SetUDPSize(1232)
		subnet := &mdns.EDNS0_SUBNET{
			Code:          mdns.EDNS0SUBNET,
			SourceNetmask: uint8(ecs.Bits()),
			Address:       net.IP(ecs.Addr().AsSlice()),
		}
		if ecs.Addr().Is4() {
			subnet.Family = 1
		} else {
			subnet.Family = 2
		}
		opt.Option = append(opt.Option, subnet)
		q.Extra = append(q.Extra, opt)
	}
	packed, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	out := Answer(packed, client, ns, places, true)
	if out == nil {
		t.Fatalf("no answer to %s %s", name, mdns.TypeToString[qtype])
	}
	reply := new(mdns.Msg)
	if err := reply.Unpack(out); err != nil {
		t.Fatal(err)
	}
	if reply.Id != q.Id || !reply.Response {
		t.Fatalf("reply %+v doesn't answer the query", reply.MsgHdr)
	}
	return reply
}

func addresses(t *testing.T, reply *mdns.Msg) []string {
	t.Helper()
	out := []string{}
	for _, rr := range reply.Answer {
		switch rr := rr.(type) {
		case *mdns.A:
			out = append(out, rr.A.String())
		case *mdns.AAAA:
			out = append(out, rr.AAAA.String())
		}
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNearestOnlyForECS(t *testing.T) {
	subnet := netip.MustParsePrefix("49.204.0.0/24")
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, &subnet, zone())

	if got, want := addresses(t, reply), []string{"203.0.113.40"}; !equal(got, want) {
		t.Fatalf("got %v, want Bengaluru alone: Singapore is far farther", got)
	}
	if reply.Answer[0].Header().Ttl != 30 {
		t.Errorf("TTL %d, want 30", reply.Answer[0].Header().Ttl)
	}
	if !reply.Authoritative {
		t.Error("not authoritative")
	}
	opt := reply.IsEdns0()
	if opt == nil {
		t.Fatal("no OPT in the reply")
	}
	var scope uint8 = 255
	for _, o := range opt.Option {
		if s, ok := o.(*mdns.EDNS0_SUBNET); ok {
			scope = s.SourceScope
		}
	}
	if scope != 24 {
		t.Errorf("ECS scope %d, want 24", scope)
	}
}

func TestNearestFromResolverWithoutECS(t *testing.T) {
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, nil, zone())

	if got, want := addresses(t, reply), []string{"203.0.113.10"}; !equal(got, want) {
		t.Fatalf("got %v, want London alone", got)
	}
}

func TestSecondEdgeOnlyWhenAlmostAsNear(t *testing.T) {
	ns := zone()
	// Slough, about 30 km from London: as good a choice for a visitor in England.
	slough := proto.NameserverEdge{IPv4: netip.MustParseAddr("203.0.113.11"), Latitude: 51.51, Longitude: -0.59, Units: 2}
	ns.Edges = append(ns.Edges, slough)
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, nil, ns)

	if got, want := addresses(t, reply), []string{"203.0.113.11", "203.0.113.10"}; !equal(got, want) {
		t.Fatalf("got %v, want Slough then London, and not Ashburn", got)
	}
}

func TestNearestAloneWhenOthersFar(t *testing.T) {
	ns := zone()
	ns.Edges = []proto.NameserverEdge{singapore, london, ashburn}
	subnet := netip.MustParsePrefix("49.204.0.0/24")
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, &subnet, ns)

	if got, want := addresses(t, reply), []string{"203.0.113.20"}; !equal(got, want) {
		t.Fatalf("got %v, want Singapore alone for India", got)
	}
}

func TestUnknownLocationPicksMostUnits(t *testing.T) {
	reply := ask(t, "edge.example.com.", mdns.TypeA, unplaced, nil, zone())

	if got, want := addresses(t, reply), []string{"203.0.113.30", "203.0.113.10"}; !equal(got, want) {
		t.Fatalf("got %v, want Ashburn (9 units) then London (5)", got)
	}
}

func TestAAAAOnlyEdgesWithIPv6(t *testing.T) {
	ns := zone()
	if got := addresses(t, ask(t, "edge.example.com.", mdns.TypeAAAA, ukResolver, nil, ns)); len(got) != 0 {
		t.Fatalf("got %v, want no AAAA while no edge has IPv6", got)
	}
	v6 := netip.MustParseAddr("2001:db8::40")
	ns.Edges[3].IPv6 = &v6
	reply := ask(t, "edge.example.com.", mdns.TypeAAAA, ukResolver, nil, ns)
	if got := addresses(t, reply); !equal(got, []string{"2001:db8::40"}) {
		t.Fatalf("got %v, want the one edge with IPv6", got)
	}
	if reply.Rcode != mdns.RcodeSuccess {
		t.Fatalf("rcode %s, want NOERROR", mdns.RcodeToString[reply.Rcode])
	}
}

func TestNSNameAnswersItsAddressTTL3600(t *testing.T) {
	reply := ask(t, "ns2.edge.example.com.", mdns.TypeA, ukResolver, nil, zone())
	if got := addresses(t, reply); !equal(got, []string{"203.0.113.20"}) {
		t.Fatalf("got %v, want ns2's address", got)
	}
	if reply.Answer[0].Header().Ttl != 3600 {
		t.Errorf("TTL %d, want 3600", reply.Answer[0].Header().Ttl)
	}
	reply = ask(t, "ns2.edge.example.com.", mdns.TypeAAAA, ukResolver, nil, zone())
	if got := addresses(t, reply); !equal(got, []string{"2001:db8::2"}) {
		t.Fatalf("got %v, want ns2's IPv6", got)
	}
}

func TestApexSOAAndNS(t *testing.T) {
	reply := ask(t, "edge.example.com.", mdns.TypeSOA, ukResolver, nil, zone())
	soa, ok := reply.Answer[0].(*mdns.SOA)
	if !ok || soa.Ns != "ns1.edge.example.com." || soa.Serial != 1_800_000_000 {
		t.Fatalf("got %v, want the SOA naming ns1 with the serial", reply.Answer)
	}
	reply = ask(t, "edge.example.com.", mdns.TypeNS, ukResolver, nil, zone())
	if len(reply.Answer) != 2 {
		t.Fatalf("got %v, want two NS records", reply.Answer)
	}
	if len(reply.Extra) < 2 {
		t.Fatalf("got extra %v, want glue for both", reply.Extra)
	}
}

func TestOtherNameInZoneNXDOMAIN(t *testing.T) {
	reply := ask(t, "www.edge.example.com.", mdns.TypeA, ukResolver, nil, zone())
	if reply.Rcode != mdns.RcodeNameError {
		t.Fatalf("rcode %s, want NXDOMAIN", mdns.RcodeToString[reply.Rcode])
	}
	if len(reply.Ns) != 1 {
		t.Fatalf("authority %v, want the SOA", reply.Ns)
	}
}

func TestOutsideZoneRefused(t *testing.T) {
	reply := ask(t, "example.org.", mdns.TypeA, ukResolver, nil, zone())
	if reply.Rcode != mdns.RcodeRefused {
		t.Fatalf("rcode %s, want REFUSED", mdns.RcodeToString[reply.Rcode])
	}
	reply = ask(t, "notedge.example.com.", mdns.TypeA, ukResolver, nil, zone())
	if reply.Rcode != mdns.RcodeRefused {
		t.Fatalf("rcode %s for a name that only ends like the zone, want REFUSED", mdns.RcodeToString[reply.Rcode])
	}
}

func TestCaseInsensitiveName(t *testing.T) {
	reply := ask(t, "EDGE.Example.COM.", mdns.TypeA, ukResolver, nil, zone())
	if got, want := addresses(t, reply), []string{"203.0.113.10"}; !equal(got, want) {
		t.Fatalf("got %v, want London, as for the lower-case name", got)
	}
}

func TestAnyMinimal(t *testing.T) {
	reply := ask(t, "edge.example.com.", mdns.TypeANY, ukResolver, nil, zone())
	if len(reply.Answer) != 1 {
		t.Fatalf("got %v, want one record", reply.Answer)
	}
	if hinfo, ok := reply.Answer[0].(*mdns.HINFO); !ok || hinfo.Cpu != "RFC8482" {
		t.Fatalf("got %v, want HINFO RFC8482", reply.Answer[0])
	}
}

func TestAnswerFits512(t *testing.T) {
	ns := zone()
	for i := range 30 {
		ns.Edges = append(ns.Edges, proto.NameserverEdge{
			IPv4:     netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}),
			Latitude: float64(i), Longitude: float64(i),
		})
	}
	q := new(mdns.Msg)
	q.SetQuestion("edge.example.com.", mdns.TypeNS)
	packed, _ := q.Pack()
	if out := Answer(packed, ukResolver, ns, places, true); len(out) > 512 {
		t.Fatalf("answer is %d bytes, want at most 512", len(out))
	}
}

func TestEmptyEdgesServfail(t *testing.T) {
	ns := zone()
	ns.Edges = nil
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, nil, ns)
	if reply.Rcode != mdns.RcodeServerFailure {
		t.Fatalf("rcode %s, want SERVFAIL", mdns.RcodeToString[reply.Rcode])
	}
}

func TestGarbageDropped(t *testing.T) {
	if out := Answer([]byte{1, 2, 3}, ukResolver, zone(), places, true); out != nil {
		t.Fatalf("got %v, want nothing for garbage", out)
	}
}

func TestNoZoneRefused(t *testing.T) {
	reply := ask(t, "edge.example.com.", mdns.TypeA, ukResolver, nil, nil)
	if reply.Rcode != mdns.RcodeRefused {
		t.Fatalf("rcode %s, want REFUSED while not a nameserver", mdns.RcodeToString[reply.Rcode])
	}
}
