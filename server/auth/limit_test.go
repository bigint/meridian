package auth

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

var (
	attacker = netip.MustParseAddr("203.0.114.7")
	owner    = netip.MustParseAddr("198.51.101.9")
	start    = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
)

const email = "owner@example.com"

func TestFailuresWaitLonger(t *testing.T) {
	l := NewLimiter()
	now := start
	for range emailTries {
		if wait := l.Wait(attacker, email, now); wait != 0 {
			t.Fatalf("made to wait %v too soon", wait)
		}
		l.Failed(attacker, email, now)
	}
	for _, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, longestWait, longestWait} {
		if wait := l.Wait(attacker, " Owner@Example.com", now); wait != want {
			t.Fatalf("waits %v, not %v", wait, want)
		}
		now = now.Add(want)
		if wait := l.Wait(attacker, email, now); wait != 0 {
			t.Fatalf("%v more after its wait", wait)
		}
		l.Failed(attacker, email, now)
	}
	if wait := l.Wait(attacker, email, now.Add(forgetAfter)); wait != 0 {
		t.Fatalf("not forgotten: %v", wait)
	}
}

// However hard someone tries an owner's email, the owner can sign in from anywhere else.
func TestOwnerIsNotLockedOut(t *testing.T) {
	l := NewLimiter()
	for i := range 500 {
		l.Failed(attacker, email, start.Add(time.Duration(i)*time.Second))
		l.Failed(netip.Addr{}, email, start)
	}
	if wait := l.Wait(owner, email, start.Add(500*time.Second)); wait != 0 {
		t.Fatalf("the owner waits %v", wait)
	}
	if wait := l.Wait(netip.Addr{}, email, start); wait != 0 {
		t.Fatalf("an unknown address waits %v", wait)
	}
}

func TestAddressIsLimitedAcrossEmails(t *testing.T) {
	l := NewLimiter()
	for i := range addressTries {
		l.Failed(attacker, fmt.Sprintf("%d@example.com", i), start)
	}
	if l.Wait(attacker, "new@example.com", start) == 0 {
		t.Fatal("a new email isn't limited")
	}
	l.SignedIn(attacker, "0@example.com")
	if l.Wait(attacker, "new@example.com", start) == 0 {
		t.Fatal("signing in to one account cleared the address")
	}
	v6 := NewLimiter()
	for i := range emailTries {
		v6.Failed(netip.MustParseAddr(fmt.Sprintf("2001:db8::%d", i+1)), email, start)
	}
	if v6.Wait(netip.MustParseAddr("2001:db8::ffff"), email, start) == 0 {
		t.Fatal("another address of the same /64 isn't limited")
	}
}

func TestLimiterIsBounded(t *testing.T) {
	l := NewLimiter()
	for i := range maxTracked {
		l.Failed(attacker, fmt.Sprintf("%d@example.com", i), start)
	}
	if len(l.failed) > maxTracked {
		t.Fatalf("keeps %d", len(l.failed))
	}
}
