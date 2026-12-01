package main

import (
	"bytes"
	"testing"

	"github.com/bigint/meridian/server/internal/auth"
)

func TestSetupCodeSubcommand(t *testing.T) {
	env := map[string]string{"SECRET_KEY_BASE": "test-secret"}
	var out bytes.Buffer

	code := run([]string{"setup-code"}, func(k string) string { return env[k] }, &out)

	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if want := auth.SetupCode("test-secret") + "\n"; out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
}
