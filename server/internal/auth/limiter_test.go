package auth

import (
	"testing"
	"time"
)

func TestLimiterAllowsTenInThreeMinutes(t *testing.T) {
	c := newClock()
	l := NewLimiter(10, 3*time.Minute, c.Now)
	for i := 1; i <= 10; i++ {
		if !l.Allow("192.0.2.1") {
			t.Fatalf("call %d refused", i)
		}
	}
	if l.Allow("192.0.2.1") {
		t.Fatal("call 11 allowed")
	}
	if !l.Allow("198.51.100.7") {
		t.Fatal("another key refused")
	}
	c.Advance(3 * time.Minute)
	if !l.Allow("192.0.2.1") {
		t.Fatal("still refused after the window")
	}
}

func TestLimiterDropsIdleKeys(t *testing.T) {
	c := newClock()
	l := NewLimiter(2, time.Minute, c.Now)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	c.Advance(2 * time.Minute)
	l.Allow("d")
	if n := l.size(); n != 1 {
		t.Fatalf("%d keys kept", n)
	}
}
