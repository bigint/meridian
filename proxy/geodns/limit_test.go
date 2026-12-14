package geodns

import (
	"net/netip"
	"testing"
	"time"
)

func TestLimiterAllows50ThenDrops(t *testing.T) {
	l := NewLimiter(50)
	now := time.Unix(1_800_000_000, 0)
	source := netip.MustParseAddr("198.51.100.1")
	for i := range 50 {
		if !l.Allow(source, now) {
			t.Fatalf("query %d refused, want the first 50 allowed", i+1)
		}
	}
	if l.Allow(source, now) {
		t.Fatal("query 51 allowed in the same instant, want refused")
	}
	if !l.Allow(netip.MustParseAddr("198.51.100.2"), now) {
		t.Fatal("another source refused, want its own allowance")
	}
}

func TestLimiterRefillsAfterOneSecond(t *testing.T) {
	l := NewLimiter(50)
	now := time.Unix(1_800_000_000, 0)
	source := netip.MustParseAddr("198.51.100.1")
	for range 50 {
		l.Allow(source, now)
	}
	later := now.Add(time.Second)
	for i := range 50 {
		if !l.Allow(source, later) {
			t.Fatalf("query %d a second later refused, want allowed", i+1)
		}
	}
}
