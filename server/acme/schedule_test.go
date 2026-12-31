package acme

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func TestNextTryBackoff(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour, 6 * time.Hour}
	for i, step := range want {
		if got := NextTry(i+1, now, nil, nil, now); !got.Equal(now.Add(step)) {
			t.Errorf("attempt %d: got +%v, want +%v", i+1, got.Sub(now), step)
		}
	}
}

func TestNextTryRespectsRetryAfter(t *testing.T) {
	later := now.Add(40 * time.Minute)
	if got := NextTry(1, now, nil, &later, now); !got.Equal(later) {
		t.Fatalf("got +%v, want +40m", got.Sub(now))
	}
	sooner := now.Add(time.Minute)
	if got := NextTry(1, now, nil, &sooner, now); !got.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("a sooner Retry-After shortened the backoff: +%v", got.Sub(now))
	}
}

func TestFailedAfter72h(t *testing.T) {
	first := now.Add(-72 * time.Hour)
	if got := NextTry(9, first, nil, nil, now); !got.Equal(never) {
		t.Fatalf("got %v, want never", got)
	}
	if !GaveUp(first, nil, now) || GaveUp(now.Add(-71*time.Hour), nil, now) {
		t.Fatal("GaveUp disagrees with 72h")
	}
}

func TestRenewalFailsPastExpiry(t *testing.T) {
	first := now.Add(-20 * 24 * time.Hour)
	for expired, want := range map[time.Duration]bool{-time.Hour: false, 71 * time.Hour: false, 72 * time.Hour: true} {
		notAfter := now.Add(-expired)
		if got := GaveUp(first, &notAfter, now); got != want {
			t.Errorf("expired for %v: gave up %v, not %v", expired, got, want)
		}
	}
	good := now.Add(time.Hour)
	if got := NextTry(99, first, &good, nil, now); !got.Equal(now.Add(6 * time.Hour)) {
		t.Errorf("got +%v, want +6h", got.Sub(now))
	}
}

func TestRenewAt30DaysBeforeExpiry(t *testing.T) {
	notAfter := now.Add(90 * 24 * time.Hour)
	if got := RenewAt(notAfter); !got.Equal(now.Add(60 * 24 * time.Hour)) {
		t.Fatalf("got %v", got)
	}
}

func TestWaitingCadence(t *testing.T) {
	if got := Waiting(now.Add(-30*time.Minute), now); !got.Equal(now.Add(time.Minute)) {
		t.Errorf("fresh: got +%v", got.Sub(now))
	}
	if got := Waiting(now.Add(-2*time.Hour), now); !got.Equal(now.Add(15 * time.Minute)) {
		t.Errorf("old: got +%v", got.Sub(now))
	}
}
