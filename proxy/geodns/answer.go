package geodns

import (
	"cmp"
	"net"
	"net/netip"
	"slices"
	"strings"

	mdns "github.com/miekg/dns"

	"github.com/bigint/meridian/proto"
)

const (
	// edgeTTL is short: an edge that stops answering leaves resolvers' caches soon.
	edgeTTL = 30
	// nameTTL is for the nameservers' own addresses, which seldom change.
	nameTTL = 3600
	// answered is the most edges one answer lists, nearest first.
	answered = 2
	// nearbyKm: past the nearest edge, an answer lists only edges at most this much farther from
	// the visitor, so a resolver that reorders the answer can't send the visitor across the world.
	nearbyKm = 1000
	// maxUDP is the most a UDP answer may take, whatever the query offers: small answers can't be
	// used to amplify an attack.
	maxUDP = 512
	// The ECS scope: answers hold for the visitor's /24 or /56.
	scopeIPv4 = 24
	scopeIPv6 = 56
)

// Answer answers one DNS query for the edge address from client. It is nil for a message to drop:
// one that can't be read, or isn't a query. ns nil means this server answers no zone.
func Answer(message []byte, client netip.Addr, ns *proto.Nameserver, loc Locator, udp bool) []byte {
	query := new(mdns.Msg)
	if err := query.Unpack(message); err != nil || query.Response {
		return nil
	}
	reply := new(mdns.Msg)
	reply.SetReply(query)
	reply.RecursionAvailable = false
	if query.Opcode != mdns.OpcodeQuery || len(query.Question) != 1 {
		reply.Rcode = mdns.RcodeNotImplemented
		if len(query.Question) != 1 {
			reply.Rcode = mdns.RcodeFormatError
		}
		return pack(reply, udp)
	}
	question := query.Question[0]
	name := strings.TrimSuffix(strings.ToLower(question.Name), ".")
	if ns == nil || question.Qclass != mdns.ClassINET || !inZone(name, ns.Zone) {
		reply.Rcode = mdns.RcodeRefused
		return pack(reply, udp)
	}
	reply.Authoritative = true
	located, scope := where(query, client, loc)
	if scope != nil {
		opt := new(mdns.OPT)
		opt.Hdr = mdns.RR_Header{Name: ".", Rrtype: mdns.TypeOPT}
		opt.SetUDPSize(1232)
		opt.Option = append(opt.Option, scope)
		reply.Extra = append(reply.Extra, opt)
	} else if query.IsEdns0() != nil {
		reply.SetEdns0(1232, false)
	}
	fqdn := mdns.Fqdn(name)
	switch {
	case question.Qtype == mdns.TypeANY:
		reply.Answer = append(reply.Answer, &mdns.HINFO{
			Hdr: header(fqdn, mdns.TypeHINFO, nameTTL), Cpu: "RFC8482", Os: "",
		})
	case name == ns.Zone:
		answerZone(reply, question.Qtype, ns, located)
	default:
		named, ok := nameserverNamed(ns, name)
		if !ok {
			reply.Rcode = mdns.RcodeNameError
			reply.Ns = append(reply.Ns, soa(ns))
			break
		}
		switch question.Qtype {
		case mdns.TypeA:
			reply.Answer = append(reply.Answer, &mdns.A{Hdr: header(fqdn, mdns.TypeA, nameTTL), A: net.IP(named.IPv4.AsSlice())})
		case mdns.TypeAAAA:
			if named.IPv6 != nil {
				reply.Answer = append(reply.Answer, &mdns.AAAA{Hdr: header(fqdn, mdns.TypeAAAA, nameTTL), AAAA: net.IP(named.IPv6.AsSlice())})
			}
		}
		if len(reply.Answer) == 0 {
			reply.Ns = append(reply.Ns, soa(ns))
		}
	}
	return pack(reply, udp)
}

// answerZone answers a question about the edge address itself.
func answerZone(reply *mdns.Msg, qtype uint16, ns *proto.Nameserver, located *place) {
	fqdn := mdns.Fqdn(ns.Zone)
	switch qtype {
	case mdns.TypeA:
		if len(ns.Edges) == 0 {
			reply.Rcode = mdns.RcodeServerFailure
			return
		}
		for _, e := range nearest(ns.Edges, located, func(proto.NameserverEdge) bool { return true }) {
			reply.Answer = append(reply.Answer, &mdns.A{Hdr: header(fqdn, mdns.TypeA, edgeTTL), A: net.IP(e.IPv4.AsSlice())})
		}
	case mdns.TypeAAAA:
		for _, e := range nearest(ns.Edges, located, func(e proto.NameserverEdge) bool { return e.IPv6 != nil }) {
			reply.Answer = append(reply.Answer, &mdns.AAAA{Hdr: header(fqdn, mdns.TypeAAAA, edgeTTL), AAAA: net.IP(e.IPv6.AsSlice())})
		}
	case mdns.TypeSOA:
		reply.Answer = append(reply.Answer, soa(ns))
	case mdns.TypeNS:
		for _, n := range ns.Names {
			reply.Answer = append(reply.Answer, &mdns.NS{Hdr: header(fqdn, mdns.TypeNS, nameTTL), Ns: mdns.Fqdn(n.Name)})
		}
		for _, n := range ns.Names {
			reply.Extra = append(reply.Extra, &mdns.A{Hdr: header(mdns.Fqdn(n.Name), mdns.TypeA, nameTTL), A: net.IP(n.IPv4.AsSlice())})
			if n.IPv6 != nil {
				reply.Extra = append(reply.Extra, &mdns.AAAA{Hdr: header(mdns.Fqdn(n.Name), mdns.TypeAAAA, nameTTL), AAAA: net.IP(n.IPv6.AsSlice())})
			}
		}
	}
	if len(reply.Answer) == 0 && reply.Rcode == mdns.RcodeSuccess {
		reply.Ns = append(reply.Ns, soa(ns))
	}
}

// inZone is whether name is the zone or a name under it.
func inZone(name string, zone string) bool {
	return zone != "" && (name == zone || strings.HasSuffix(name, "."+zone))
}

func nameserverNamed(ns *proto.Nameserver, name string) (proto.NameserverName, bool) {
	for _, n := range ns.Names {
		if strings.EqualFold(n.Name, name) {
			return n, true
		}
	}
	return proto.NameserverName{}, false
}

type place struct {
	lat, lon float64
}

// where places the visitor by the query's client subnet, or else by the resolver; nil when it
// can't. scope is the ECS option to echo, nil when the query sent none.
func where(query *mdns.Msg, client netip.Addr, loc Locator) (*place, *mdns.EDNS0_SUBNET) {
	from := client
	var echo *mdns.EDNS0_SUBNET
	if opt := query.IsEdns0(); opt != nil {
		for _, o := range opt.Option {
			subnet, ok := o.(*mdns.EDNS0_SUBNET)
			if !ok {
				continue
			}
			addr, ok := netip.AddrFromSlice(subnet.Address)
			echo = &mdns.EDNS0_SUBNET{
				Code: mdns.EDNS0SUBNET, Family: subnet.Family,
				SourceNetmask: subnet.SourceNetmask, Address: subnet.Address,
			}
			if subnet.Family == 1 {
				echo.SourceScope = min(subnet.SourceNetmask, scopeIPv4)
			} else {
				echo.SourceScope = min(subnet.SourceNetmask, scopeIPv6)
			}
			if ok && subnet.SourceNetmask > 0 {
				from = addr.Unmap()
			}
		}
	}
	lat, lon, ok := loc.Locate(from)
	if !ok {
		return nil, echo
	}
	return &place{lat: lat, lon: lon}, echo
}

// nearest is up to `answered` of the edges that pass keep: with a place, the nearest and any others
// within nearbyKm of its distance, nearest first; with no place, those running the most units first.
func nearest(edges []proto.NameserverEdge, at *place, keep func(proto.NameserverEdge) bool) []proto.NameserverEdge {
	picked := []proto.NameserverEdge{}
	for _, e := range edges {
		if keep(e) {
			picked = append(picked, e)
		}
	}
	slices.SortStableFunc(picked, func(a, b proto.NameserverEdge) int {
		if at != nil {
			da := proto.DistanceKm(at.lat, at.lon, a.Latitude, a.Longitude)
			db := proto.DistanceKm(at.lat, at.lon, b.Latitude, b.Longitude)
			if c := cmp.Compare(da, db); c != 0 {
				return c
			}
		} else if c := cmp.Compare(b.Units, a.Units); c != 0 {
			return c
		}
		return a.IPv4.Compare(b.IPv4)
	})
	picked = picked[:min(len(picked), answered)]
	if at == nil || len(picked) == 0 {
		return picked
	}
	limit := proto.DistanceKm(at.lat, at.lon, picked[0].Latitude, picked[0].Longitude) + nearbyKm
	return slices.DeleteFunc(picked, func(e proto.NameserverEdge) bool {
		return proto.DistanceKm(at.lat, at.lon, e.Latitude, e.Longitude) > limit
	})
}

func header(name string, rrtype uint16, ttl uint32) mdns.RR_Header {
	return mdns.RR_Header{Name: name, Rrtype: rrtype, Class: mdns.ClassINET, Ttl: ttl}
}

func soa(ns *proto.Nameserver) *mdns.SOA {
	primary := "ns1." + ns.Zone
	if len(ns.Names) > 0 {
		primary = ns.Names[0].Name
	}
	return &mdns.SOA{
		Hdr:     header(mdns.Fqdn(ns.Zone), mdns.TypeSOA, edgeTTL),
		Ns:      mdns.Fqdn(primary),
		Mbox:    mdns.Fqdn("hostmaster." + ns.Zone),
		Serial:  ns.Serial,
		Refresh: 3600,
		Retry:   600,
		Expire:  604800,
		Minttl:  edgeTTL,
	}
}

// pack packs the reply; over UDP it is cut to maxUDP, with the TC bit set when anything was left
// out.
func pack(reply *mdns.Msg, udp bool) []byte {
	if udp {
		reply.Truncate(maxUDP)
	}
	out, err := reply.Pack()
	if err != nil {
		return nil
	}
	return out
}
