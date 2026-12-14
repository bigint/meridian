package edge

import (
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func candidate(id string, ipv4 string, lat, lon float64) Candidate {
	return Candidate{
		ID:   uuid.MustParse(id),
		IPv4: netip.MustParseAddr(ipv4),
		Lat:  lat, Lon: lon,
		Live: true,
	}
}

var (
	lhr = candidate("00000000-0000-0000-0000-000000000001", "203.0.113.1", 51.51, -0.13)
	fra = candidate("00000000-0000-0000-0000-000000000002", "203.0.113.2", 50.11, 8.68)
	iad = candidate("00000000-0000-0000-0000-000000000003", "203.0.113.3", 39.04, -77.49)
	sin = candidate("00000000-0000-0000-0000-000000000004", "203.0.113.4", 1.35, 103.82)
	blr = candidate("00000000-0000-0000-0000-000000000005", "203.0.113.5", 12.97, 77.59)
)

func ids(cs []Candidate) []uuid.UUID {
	out := []uuid.UUID{}
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestProbeTargetsNearestThree(t *testing.T) {
	got := ProbeTargets(lhr.ID, []Candidate{lhr, fra, iad, sin, blr})
	want := []uuid.UUID{fra.ID, iad.ID, blr.ID}
	if len(got) != 3 {
		t.Fatalf("got %d targets, want 3: %+v", len(got), got)
	}
	for i := range want {
		if got[i].Server != want[i] {
			t.Errorf("target %d: got %v, want %v", i, got[i].Server, want[i])
		}
	}
	if got[0].Address != fra.IPv4 {
		t.Errorf("address %v, want %v", got[0].Address, fra.IPv4)
	}
}

func TestProbeTargetsExcludeSelf(t *testing.T) {
	for _, target := range ProbeTargets(lhr.ID, []Candidate{lhr, fra}) {
		if target.Server == lhr.ID {
			t.Fatal("an edge probes itself")
		}
	}
	if got := ProbeTargets(lhr.ID, []Candidate{lhr}); len(got) != 0 {
		t.Fatalf("got %+v, want none for a lone edge", got)
	}
}

func TestProbeTargetsNoneForNonCandidate(t *testing.T) {
	if got := ProbeTargets(uuid.New(), []Candidate{lhr, fra}); len(got) != 0 {
		t.Fatalf("got %+v, want none for a server that isn't an edge", got)
	}
}

func TestUnprobedIsReachable(t *testing.T) {
	if !Reachable([]Candidate{lhr}, nil, now)[lhr.ID] {
		t.Fatal("a lone edge isn't reachable")
	}
}

func probe(from, to Candidate, failures int) Probe {
	return Probe{Prober: from.ID, Target: to.ID, Failures: failures, ReportedAt: now.Add(-10 * time.Second)}
}

func TestOutOnlyWhenEveryProberFailsThrice(t *testing.T) {
	edges := []Candidate{lhr, fra, iad}
	if !Reachable(edges, []Probe{probe(fra, lhr, 3), probe(iad, lhr, 2)}, now)[lhr.ID] {
		t.Fatal("out while one prober has failed only twice")
	}
	if Reachable(edges, []Probe{probe(fra, lhr, 3), probe(iad, lhr, 3)}, now)[lhr.ID] {
		t.Fatal("in while every prober failed three times")
	}
}

func TestBackAfterOneSuccess(t *testing.T) {
	edges := []Candidate{lhr, fra}
	if !Reachable(edges, []Probe{probe(fra, lhr, 0)}, now)[lhr.ID] {
		t.Fatal("out after a success")
	}
}

func TestStaleProbesDontCount(t *testing.T) {
	edges := []Candidate{lhr, fra}
	old := probe(fra, lhr, 9)
	old.ReportedAt = now.Add(-5 * time.Minute)
	if !Reachable(edges, []Probe{old}, now)[lhr.ID] {
		t.Fatal("an old failure keeps the edge out")
	}
}

func TestDeadProberDoesntCount(t *testing.T) {
	deadFra := fra
	deadFra.Live = false
	if !Reachable([]Candidate{lhr, deadFra}, []Probe{probe(deadFra, lhr, 5)}, now)[lhr.ID] {
		t.Fatal("a silent prober's failures keep the edge out")
	}
}

func TestHeldEdgeLeavesAnswers(t *testing.T) {
	held := fra
	held.Held = true
	edges := []Candidate{lhr, held}
	got := ids(Answering(edges, Reachable(edges, nil, now)))
	if len(got) != 1 || got[0] != lhr.ID {
		t.Fatalf("got %v, want only the edge that isn't held", got)
	}
}

func TestNeverEmptyFallsBackToLive(t *testing.T) {
	heldLhr, heldFra := lhr, fra
	heldLhr.Held, heldFra.Held = true, true
	deadIad := iad
	deadIad.Live = false
	edges := []Candidate{heldLhr, heldFra, deadIad}
	got := ids(Answering(edges, Reachable(edges, nil, now)))
	if len(got) != 2 || got[0] != lhr.ID || got[1] != fra.ID {
		t.Fatalf("got %v, want the two live edges when none passes", got)
	}
}

func TestNeverEmptyFallsBackToAll(t *testing.T) {
	a, b := lhr, fra
	a.Live, b.Live = false, false
	edges := []Candidate{a, b}
	if got := Answering(edges, Reachable(edges, nil, now)); len(got) != 2 {
		t.Fatalf("got %v, want every edge when none is live", ids(got))
	}
}

func TestAnsweringFellBack(t *testing.T) {
	heldLhr := lhr
	heldLhr.Held = true
	edges := []Candidate{heldLhr}
	if !FellBack(edges, Reachable(edges, nil, now)) {
		t.Fatal("not fallen back with no edge passing")
	}
	if FellBack([]Candidate{lhr}, Reachable([]Candidate{lhr}, nil, now)) {
		t.Fatal("fallen back with a healthy edge")
	}
}
