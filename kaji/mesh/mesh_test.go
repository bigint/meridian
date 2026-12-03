package mesh

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/bigint/meridian/kaji/nodeapi"
)

func TestPeersConfig(t *testing.T) {
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	peerKey, _ := wgtypes.GeneratePrivateKey()
	m := nodeapi.Mesh{
		Address: "10.210.0.5/16", Subnet: "10.211.3.0/24", ListenPort: 51820,
		Peers: []nodeapi.Peer{{
			PublicKey:  peerKey.PublicKey().String(),
			Endpoint:   "203.0.113.9:51820",
			AllowedIPs: []string{"10.210.0.9/32", "10.211.4.0/24"},
		}},
	}
	cfg, err := peersConfig(m, priv)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ReplacePeers || cfg.PrivateKey == nil || *cfg.PrivateKey != priv || cfg.ListenPort == nil || *cfg.ListenPort != 51820 {
		t.Fatalf("config = %+v", cfg)
	}
	if len(cfg.Peers) != 1 {
		t.Fatalf("peers = %+v", cfg.Peers)
	}
	p := cfg.Peers[0]
	var allowed []string
	for _, n := range p.AllowedIPs {
		allowed = append(allowed, n.String())
	}
	if p.PublicKey != peerKey.PublicKey() || !p.ReplaceAllowedIPs || p.Endpoint.String() != "203.0.113.9:51820" ||
		!slices.Equal(allowed, []string{"10.210.0.9/32", "10.211.4.0/24"}) || p.PersistentKeepaliveInterval == nil {
		t.Fatalf("peer = %+v (allowed %v)", p, allowed)
	}

	m.Peers[0].PublicKey = "not a key"
	if _, err := peersConfig(m, priv); err == nil {
		t.Fatal("a bad public key was taken")
	}
}

func TestRoutes(t *testing.T) {
	m := nodeapi.Mesh{Peers: []nodeapi.Peer{
		{AllowedIPs: []string{"10.210.0.9/32", "10.211.4.0/24"}},
		{AllowedIPs: []string{"10.210.0.2/32"}},
	}}
	got := subnetRoutes(m)
	want := []*net.IPNet{mustCIDR(t, "10.211.4.0/24")}
	if len(got) != 1 || got[0].String() != want[0].String() {
		t.Fatalf("routes = %v", got)
	}
}

func mustCIDR(t *testing.T, s string) *net.IPNet {
	t.Helper()
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestKeyStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wg", "private.key")
	first, err := Key(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Key(path)
	if err != nil || second != first {
		t.Fatalf("second key %q, %v; first %q", second, err, first)
	}
	if _, err := wgtypes.ParseKey(first); err != nil {
		t.Fatalf("public key %q: %v", first, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
}
