package vault

import (
	"bytes"
	"strings"
	"testing"
)

func newTestVault(t *testing.T) *Vault {
	t.Helper()
	v, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSealOpenRoundTrip(t *testing.T) {
	v := newTestVault(t)
	nonce, ct, err := v.Seal(42, "DATABASE_URL", "postgres://user:pw@db/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(nonce) != 12 {
		t.Fatalf("nonce length %d, want 12", len(nonce))
	}
	if bytes.Contains(ct, []byte("postgres")) {
		t.Fatal("ciphertext contains the plaintext")
	}
	got, err := v.Open(42, "DATABASE_URL", nonce, ct)
	if err != nil {
		t.Fatal(err)
	}
	if got != "postgres://user:pw@db/app" {
		t.Fatalf("got %q", got)
	}
}

func TestSealUsesFreshNonces(t *testing.T) {
	v := newTestVault(t)
	n1, c1, _ := v.Seal(1, "K", "same")
	n2, c2, _ := v.Seal(1, "K", "same")
	if bytes.Equal(n1, n2) || bytes.Equal(c1, c2) {
		t.Fatal("two seals of the same value reused a nonce or produced the same ciphertext")
	}
}

func TestOpenWrongProjectFails(t *testing.T) {
	v := newTestVault(t)
	nonce, ct, _ := v.Seal(1, "K", "value")
	if _, err := v.Open(2, "K", nonce, ct); err == nil {
		t.Fatal("a value opened under another project")
	}
}

func TestOpenWrongNameFails(t *testing.T) {
	v := newTestVault(t)
	nonce, ct, _ := v.Seal(1, "K", "value")
	if _, err := v.Open(1, "OTHER", nonce, ct); err == nil {
		t.Fatal("a value opened under another name")
	}
}

func TestOpenTamperedCiphertextFails(t *testing.T) {
	v := newTestVault(t)
	nonce, ct, _ := v.Seal(1, "K", "value")
	ct[0] ^= 0x01
	if _, err := v.Open(1, "K", nonce, ct); err == nil {
		t.Fatal("tampered ciphertext opened")
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		_, err := New(make([]byte, n))
		if err == nil || !strings.Contains(err.Error(), "32") {
			t.Fatalf("key of %d bytes: got %v", n, err)
		}
	}
}
