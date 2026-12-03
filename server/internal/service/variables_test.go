package service

import (
	"bytes"
	"maps"
	"testing"

	"github.com/bigint/meridian/server/internal/vault"
)

func testVault(t *testing.T) *vault.Vault {
	t.Helper()
	v, err := vault.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEnvMeridianWins(t *testing.T) {
	s := Defaults("repo")
	env := Env(s, map[string]string{"PORT": "1", "DATABASE_URL": "postgres://x"}, Names{Service: "web", Project: "shop", PublicDomain: "web-shop-1a2b.203-0-113-7.sslip.io"})
	want := map[string]string{
		"PORT":                   "8080",
		"DATABASE_URL":           "postgres://x",
		"MERIDIAN_SERVICE_NAME":  "web",
		"MERIDIAN_PROJECT_NAME":  "shop",
		"MERIDIAN_PUBLIC_DOMAIN": "web-shop-1a2b.203-0-113-7.sslip.io",
	}
	if !maps.Equal(env, want) {
		t.Fatalf("env = %v", env)
	}
}

func TestSealRoundTrip(t *testing.T) {
	v := testVault(t)
	vars := map[string]string{"A": "1", "SECRET": "two words"}
	nonce, ct, err := Seal(v, 7, vars)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("two words")) {
		t.Fatal("the ciphertext holds a value")
	}
	got, err := Open(v, 7, nonce, ct)
	if err != nil || !maps.Equal(got, vars) {
		t.Fatalf("Open = %v, %v", got, err)
	}
	if _, err := Open(v, 8, nonce, ct); err == nil {
		t.Fatal("another service's id opened the variables")
	}
	nonce, ct, err = Seal(v, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open(v, 7, nonce, ct); err != nil || len(got) != 0 {
		t.Fatalf("no variables: %v, %v", got, err)
	}
}

func TestVariableNames(t *testing.T) {
	for name, ok := range map[string]bool{"A": true, "_x": true, "DATABASE_URL": true, "a1": true, "": false, "1A": false, "A-B": false, "A B": false} {
		if ValidVariableName(name) != ok {
			t.Errorf("ValidVariableName(%q) = %v", name, !ok)
		}
	}
}
