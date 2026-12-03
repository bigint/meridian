//go:build linux

package mesh

import (
	"context"
	"fmt"
	"net"

	"github.com/vishvananda/netlink"
	"golang.zx2c4.com/wireguard/wgctrl"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// Apply makes wg0 match m: its key, address and peers, the routes to the
// peers' container subnets, and the firewall rules. It is idempotent.
func Apply(ctx context.Context, m nodeapi.Mesh, privateKeyPath string) error {
	priv, err := privateKey(privateKeyPath)
	if err != nil {
		return err
	}
	cfg, err := peersConfig(m, priv)
	if err != nil {
		return err
	}
	addr, err := netlink.ParseAddr(m.Address)
	if err != nil {
		return fmt.Errorf("mesh address %q: %w", m.Address, err)
	}
	link, err := ensureLink()
	if err != nil {
		return err
	}
	wg, err := wgctrl.New()
	if err != nil {
		return fmt.Errorf("mesh: wgctrl: %w", err)
	}
	defer wg.Close()
	if err := wg.ConfigureDevice(Interface, cfg); err != nil {
		return fmt.Errorf("mesh: configure %s: %w", Interface, err)
	}
	if err := netlink.AddrReplace(link, addr); err != nil {
		return fmt.Errorf("mesh: address %s: %w", m.Address, err)
	}
	if err := netlink.LinkSetMTU(link, MTU); err != nil {
		return fmt.Errorf("mesh: mtu: %w", err)
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("mesh: up: %w", err)
	}
	if err := syncRoutes(link, subnetRoutes(m)); err != nil {
		return err
	}
	return allowContainers(ctx)
}

// syncRoutes routes want through link and drops the container-subnet routes
// on link that are no longer wanted.
func syncRoutes(link netlink.Link, want []*net.IPNet) error {
	keep := map[string]bool{}
	for _, dst := range want {
		keep[dst.String()] = true
		r := &netlink.Route{LinkIndex: link.Attrs().Index, Dst: dst}
		if err := netlink.RouteReplace(r); err != nil {
			return fmt.Errorf("mesh: route %s: %w", dst, err)
		}
	}
	routes, err := netlink.RouteList(link, netlink.FAMILY_V4)
	if err != nil {
		return fmt.Errorf("mesh: routes: %w", err)
	}
	_, containers, _ := net.ParseCIDR(ContainerRange)
	for _, r := range routes {
		if r.Dst == nil || keep[r.Dst.String()] || !containers.Contains(r.Dst.IP) {
			continue
		}
		if err := netlink.RouteDel(&r); err != nil {
			return fmt.Errorf("mesh: drop route %s: %w", r.Dst, err)
		}
	}
	return nil
}
