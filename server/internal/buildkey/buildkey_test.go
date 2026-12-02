package buildkey

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

func testVault(t *testing.T) *vault.Vault {
	t.Helper()
	v, err := vault.New(bytes.Repeat([]byte{7}, vault.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The first call makes the key and keeps it sealed; later calls hand back the
// same key.
func TestBuildKeyStableAcrossCalls(t *testing.T) {
	st := storetest.NewMigrated(t)
	v := testVault(t)
	ctx := context.Background()
	pub1, signer1, err := Get(ctx, st, v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pub1, "ssh-ed25519 ") {
		t.Fatalf("public key = %q, want ssh-ed25519", pub1)
	}
	if signer1.PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("signer type = %s", signer1.PublicKey().Type())
	}
	pub2, signer2, err := Get(ctx, st, v)
	if err != nil {
		t.Fatal(err)
	}
	if pub1 != pub2 || !bytes.Equal(signer1.PublicKey().Marshal(), signer2.PublicKey().Marshal()) {
		t.Fatalf("key changed between calls: %q, %q", pub1, pub2)
	}

	var n int
	var sealed []byte
	if err := st.ReadDB().QueryRow(`SELECT count(*), max(ciphertext) FROM global_secrets WHERE name = 'build_ssh_key'`).Scan(&n, &sealed); err != nil {
		t.Fatal(err)
	}
	if n != 1 || bytes.Contains(sealed, []byte("PRIVATE KEY")) {
		t.Fatalf("global_secrets rows = %d; sealed in the clear: %v", n, bytes.Contains(sealed, []byte("PRIVATE KEY")))
	}
}

func TestBuildKeyNeedsAVault(t *testing.T) {
	st := storetest.NewMigrated(t)
	if _, _, err := Get(context.Background(), st, nil); !errors.Is(err, ErrNoVault) {
		t.Fatalf("err = %v, want ErrNoVault", err)
	}
}
