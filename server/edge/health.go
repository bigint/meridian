package edge

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

const (
	// probed is how many other edges each edge probes.
	probed = 3
	// outAfter is how many failures in a row, from every edge probing it, take an edge out.
	outAfter = 3
	// probeFresh: a probe result older than this says nothing of now.
	probeFresh = time.Minute
)

// Candidate is an edge that could be in the DNS answers.
type Candidate struct {
	ID       uuid.UUID
	IPv4     netip.Addr
	IPv6     *netip.Addr
	Lat, Lon float64
	// How many units it runs.
	Units int
	// Meridian hears from it.
	Live bool
	// It holds units but runs none.
	Held bool
}

// Probe is what one edge last found probing another.
type Probe struct {
	Prober, Target uuid.UUID
	// Failures in a row; 0 after a success.
	Failures   int
	ReportedAt time.Time
}

// ProbeTargets is the edges self probes: up to 3 others, nearest first, ties by id. None when
// self isn't a candidate.
func ProbeTargets(self uuid.UUID, edges []Candidate) []proto.ProbeTarget {
	i := slices.IndexFunc(edges, func(c Candidate) bool { return c.ID == self })
	if i < 0 {
		return nil
	}
	me := edges[i]
	others := []Candidate{}
	for _, c := range edges {
		if c.ID != self {
			others = append(others, c)
		}
	}
	slices.SortFunc(others, func(a, b Candidate) int {
		da := proto.DistanceKm(me.Lat, me.Lon, a.Lat, a.Lon)
		db := proto.DistanceKm(me.Lat, me.Lon, b.Lat, b.Lon)
		if c := cmp.Compare(da, db); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	out := []proto.ProbeTarget{}
	for _, c := range others[:min(len(others), probed)] {
		out = append(out, proto.ProbeTarget{Server: c.ID, Address: c.IPv4})
	}
	return out
}

// Reachable is, for each edge, whether visitors reach it: unless every live edge that probed it
// lately failed 3 times in a row. An edge no one probes is reachable.
func Reachable(edges []Candidate, probes []Probe, now time.Time) map[uuid.UUID]bool {
	live := map[uuid.UUID]bool{}
	for _, c := range edges {
		live[c.ID] = c.Live
	}
	probers := map[uuid.UUID]int{}
	failing := map[uuid.UUID]int{}
	for _, p := range probes {
		if !live[p.Prober] || now.Sub(p.ReportedAt) > probeFresh || p.Prober == p.Target {
			continue
		}
		probers[p.Target]++
		if p.Failures >= outAfter {
			failing[p.Target]++
		}
	}
	out := map[uuid.UUID]bool{}
	for _, c := range edges {
		out[c.ID] = probers[c.ID] == 0 || failing[c.ID] < probers[c.ID]
	}
	return out
}

// Answering is the edges in the DNS answers: live, not held and reachable. Never empty while there
// are edges: failing that, every live edge; failing that, all of them.
func Answering(edges []Candidate, reachable map[uuid.UUID]bool) []Candidate {
	if healthy := healthy(edges, reachable); len(healthy) > 0 {
		return healthy
	}
	live := []Candidate{}
	for _, c := range edges {
		if c.Live {
			live = append(live, c)
		}
	}
	if len(live) > 0 {
		return live
	}
	return slices.Clone(edges)
}

// FellBack is whether no edge passes, so Answering gives edges that may not serve.
func FellBack(edges []Candidate, reachable map[uuid.UUID]bool) bool {
	return len(edges) > 0 && len(healthy(edges, reachable)) == 0
}

func healthy(edges []Candidate, reachable map[uuid.UUID]bool) []Candidate {
	out := []Candidate{}
	for _, c := range edges {
		if c.Live && !c.Held && reachable[c.ID] {
			out = append(out, c)
		}
	}
	return out
}
