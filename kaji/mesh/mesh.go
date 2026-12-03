// Package mesh keeps this server on Meridian's WireGuard mesh: interface
// wg0 with the server's mesh address, a peer for every other server, a route
// to each peer's container subnet, and the firewall rules that let
// containers on different servers reach each other.
package mesh

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/bigint/meridian/kaji/nodeapi"
)

const (
	// Interface is the mesh's network interface.
	Interface = "wg0"
	// MTU leaves room for WireGuard's overhead inside a 1500-byte packet.
	MTU = 1420
	// ContainerRange holds every node's container subnet.
	ContainerRange = "10.211.0.0/16"
	// keepalive holds NAT mappings open between servers behind NAT.
	keepalive = 25 * time.Second
)

// Key reads this server's private key from path, or makes one there with
// mode 0600 if there is none, and returns its public key.
func Key(path string) (publicKey string, err error) {
	k, err := privateKey(path)
	if err != nil {
		return "", err
	}
	return k.PublicKey().String(), nil
}

func privateKey(path string) (wgtypes.Key, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		k, err := wgtypes.ParseKey(strings.TrimSpace(string(b)))
		if err != nil {
			return wgtypes.Key{}, fmt.Errorf("mesh key %s: %w", path, err)
		}
		return k, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return wgtypes.Key{}, fmt.Errorf("mesh key: %w", err)
	}
	k, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return wgtypes.Key{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return wgtypes.Key{}, fmt.Errorf("mesh key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return privateKey(path) // made by a racing call
	}
	if err != nil {
		return wgtypes.Key{}, fmt.Errorf("mesh key: %w", err)
	}
	if _, err := f.WriteString(k.String() + "\n"); err != nil {
		f.Close()
		return wgtypes.Key{}, fmt.Errorf("mesh key: %w", err)
	}
	return k, f.Close()
}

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
