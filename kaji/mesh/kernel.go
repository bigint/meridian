//go:build linux

package mesh

import (
	"errors"
	"fmt"

	"github.com/vishvananda/netlink"
)

// ensureLink returns wg0, making it if it is missing: a kernel WireGuard
// link when the kernel has the module, else wireguard-go in this process.
func ensureLink() (netlink.Link, error) {
	if link, err := netlink.LinkByName(Interface); err == nil {
		return link, nil
	} else if !errors.As(err, new(netlink.LinkNotFoundError)) {
		return nil, fmt.Errorf("mesh: find %s: %w", Interface, err)
	}
	kernel := &netlink.GenericLink{LinkAttrs: netlink.LinkAttrs{Name: Interface}, LinkType: "wireguard"}
	if err := netlink.LinkAdd(kernel); err != nil {
		if uerr := startUserspace(); uerr != nil {
			return nil, fmt.Errorf("mesh: no kernel WireGuard (%v) and no userspace one: %w", err, uerr)
		}
	}
	link, err := netlink.LinkByName(Interface)
	if err != nil {
		return nil, fmt.Errorf("mesh: find %s: %w", Interface, err)
	}
	return link, nil
}
