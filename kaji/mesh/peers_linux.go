package mesh

import (
	"fmt"
	"net"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// keepalive holds NAT mappings open between servers behind NAT.
const keepalive = 25 * time.Second

// peersConfig is wg0's whole configuration for m: it replaces every peer, so
// a server Meridian no longer lists is dropped.
func peersConfig(m nodeapi.Mesh, priv wgtypes.Key) (wgtypes.Config, error) {
	port := m.ListenPort
	cfg := wgtypes.Config{PrivateKey: &priv, ListenPort: &port, ReplacePeers: true, Peers: []wgtypes.PeerConfig{}}
	ka := keepalive
	for _, p := range m.Peers {
		pub, err := wgtypes.ParseKey(p.PublicKey)
		if err != nil {
			return wgtypes.Config{}, fmt.Errorf("peer %s: public key: %w", p.Endpoint, err)
		}
		pc := wgtypes.PeerConfig{PublicKey: pub, ReplaceAllowedIPs: true, PersistentKeepaliveInterval: &ka}
		if p.Endpoint != "" {
			addr, err := net.ResolveUDPAddr("udp", p.Endpoint)
			if err != nil {
				return wgtypes.Config{}, fmt.Errorf("peer %s: endpoint: %w", p.Endpoint, err)
			}
			pc.Endpoint = addr
		}
		for _, cidr := range p.AllowedIPs {
			_, n, err := net.ParseCIDR(cidr)
			if err != nil {
				return wgtypes.Config{}, fmt.Errorf("peer %s: allowed IP %q: %w", p.Endpoint, cidr, err)
			}
			pc.AllowedIPs = append(pc.AllowedIPs, *n)
		}
		cfg.Peers = append(cfg.Peers, pc)
	}
	return cfg, nil
}

// subnetRoutes are the peers' container subnets, routed through wg0. A
// peer's own /32 needs no route: wg0's /16 address covers it.
func subnetRoutes(m nodeapi.Mesh) []*net.IPNet {
	var out []*net.IPNet
	for _, p := range m.Peers {
		for _, cidr := range p.AllowedIPs {
			_, n, err := net.ParseCIDR(cidr)
			if err != nil {
				continue
			}
			if ones, bits := n.Mask.Size(); ones == bits {
				continue
			}
			out = append(out, n)
		}
	}
	return out
}
