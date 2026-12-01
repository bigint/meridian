package auth

import (
	"strings"
	"testing"
)

func TestSetupCodeIsStableAndTwentyHex(t *testing.T) {
	a, b := SetupCode("secret-one"), SetupCode("secret-one")
	if a != b || len(a) != 20 {
		t.Fatalf("got %q and %q", a, b)
	}
	if a == SetupCode("secret-two") {
		t.Fatal("same code for another secret")
	}
}

func TestSignerRoundTripsAndRejects(t *testing.T) {
	s := NewSigner("secret-one")
	id, ok := s.Verify(s.Sign(42))
	if !ok || id != 42 {
		t.Fatalf("got %d %v", id, ok)
	}
	for _, bad := range []string{"", "42", "42.", "42.AAAA", "x.y", "43." + strings.SplitN(s.Sign(42), ".", 2)[1],
		"eyJfcmFpbHMiOnsibWVzc2FnZSI6Ik1nPT0ifX0=--0123abcd", NewSigner("secret-two").Sign(42), strings.Repeat("9", 400) + ".AAAA"} {
		if _, ok := s.Verify(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
