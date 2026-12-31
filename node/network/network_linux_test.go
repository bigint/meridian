package network

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// fakeTools puts iptables, iptables-restore and conntrack that only note their calls first on
// PATH; the forwarding chain is there once restored, as after a boot. cuts is conntrack's calls.
func fakeTools(t *testing.T) (dir string, cuts func() string) {
	t.Helper()
	dir = t.TempDir()
	for name, script := range map[string]string{
		"iptables": `case "$*" in
*"-S MERIDIAN-FORWARD") [ -e "$dir/chain" ] || { echo "No chain" >&2; exit 1; } ;;
*" -C "*) exit 1 ;;
esac`,
		"iptables-restore": `cat >/dev/null; [ ! -e "$dir/broken" ] || exit 2; : >"$dir/chain"`,
		"conntrack":        `[ -e "$dir/chain" ] || echo early >>"$dir/cuts"; echo "$*" >>"$dir/cuts"`,
	} {
		script = "#!/bin/sh\ndir='" + dir + "'\n" + script + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir, func() string {
		made, _ := os.ReadFile(filepath.Join(dir, "cuts"))
		return string(made)
	}
}

func oneContainer() Isolation {
	return Isolation{Local: map[netip.Addr]uuid.UUID{netip.MustParseAddr("10.0.4.7"): uuid.New()}}
}

// Docker starts containers at boot before the rules are back.
func TestConnectionsFromBeforeTheRulesAreCut(t *testing.T) {
	dir, cuts := fakeTools(t)
	firewall := NewFirewall(t.Context())
	// A first try that fails leaves them to the next.
	_ = os.WriteFile(filepath.Join(dir, "broken"), nil, 0o600)
	if _, err := firewall.Apply(false, oneContainer()); err == nil {
		t.Fatal("no error")
	}
	_ = os.Remove(filepath.Join(dir, "broken"))
	if _, err := firewall.Apply(false, oneContainer()); err != nil {
		t.Fatal(err)
	}
	if got := cuts(); got != "-D -s 10.0.4.7\n-D -d 10.0.4.7\n" {
		t.Fatalf("cut %q", got)
	}
}

// meridian-node restarting, as an upgrade does, finds its rules there: nothing was let through.
func TestConnectionsUnderTheRulesStay(t *testing.T) {
	dir, cuts := fakeTools(t)
	if err := os.WriteFile(filepath.Join(dir, "chain"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	firewall, isolation := NewFirewall(t.Context()), oneContainer()
	for range 2 {
		if _, err := firewall.Apply(false, isolation); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.TrimSpace(cuts()); got != "" {
		t.Fatalf("cut %q", got)
	}
}
