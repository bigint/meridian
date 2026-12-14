package desired

import (
	"slices"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/regions"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/world"
)

// edgeCandidates is every live node that takes public traffic at a public IPv4 address.
func edgeCandidates(w *world.World, now time.Time, started presence.Started) []edge.Candidate {
	out := []edge.Candidate{}
	for _, node := range w.ServerList() {
		if !node.IsEdge() || node.PublicIPv4 == nil {
			continue
		}
		presence.Default.Overlay(&node)
		lat, lon := place(node)
		units := 0
		for _, r := range w.Reported(node.ID) {
			if r.Status == proto.UnitStatusSucceeded {
				units++
			}
		}
		out = append(out, edge.Candidate{
			ID:    node.ID,
			IPv4:  *node.PublicIPv4,
			IPv6:  node.PublicIPv6,
			Lat:   lat,
			Lon:   lon,
			Units: units,
			Live:  !presence.Dead(node.LastSeenAt, node.NodeSeenAt, now, started),
			Held:  node.Held,
		})
	}
	return out
}

// place is the server's region's, or else its own set location; 0, 0 with neither.
func place(s servers.Server) (float64, float64) {
	if code, ok := s.RegionCode(); ok {
		if region, ok := regions.Get(code); ok {
			return region.Latitude, region.Longitude
		}
	}
	if s.Latitude != nil && s.Longitude != nil {
		return *s.Latitude, *s.Longitude
	}
	return 0, 0
}

// addEdge tells an edge which edges to probe, and a nameserver what to answer.
func addEdge(w *world.World, server *servers.Server, desired *proto.Desired, now time.Time, started presence.Started) {
	desired.Public = server.IsEdge() && server.PublicIPv4 != nil
	if desired.Public {
		desired.Certificates = w.Certificates()
	}
	candidates := edgeCandidates(w, now, started)
	desired.ProbeTargets = edge.ProbeTargets(server.ID, candidates)
	settings := w.Edge()
	nameservers := edge.Nameservers(w.ServerList(), settings.Address)
	if !slices.ContainsFunc(nameservers, func(ns edge.NS) bool { return ns.Server == server.ID }) {
		return
	}
	answering := edge.Answering(candidates, edge.Reachable(candidates, w.Probes(), now))
	zone := &proto.Nameserver{Zone: settings.Address, Names: []proto.NameserverName{}, Edges: []proto.NameserverEdge{}}
	var newest time.Time
	for _, s := range w.ServerList() {
		if s.Nameserver && s.NameserverSince != nil && s.NameserverSince.After(newest) {
			newest = *s.NameserverSince
		}
	}
	zone.Serial = uint32(newest.Unix())
	for _, ns := range nameservers {
		// No IPv6: the proxy takes visitors on IPv4 only, for now.
		zone.Names = append(zone.Names, proto.NameserverName{Name: ns.Name, IPv4: ns.IPv4})
	}
	for _, c := range answering {
		zone.Edges = append(zone.Edges, proto.NameserverEdge{
			IPv4: c.IPv4, Latitude: c.Lat, Longitude: c.Lon, Units: c.Units,
		})
	}
	desired.Nameserver = zone
}
