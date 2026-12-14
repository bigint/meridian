//go:build !linux

package network

import (
	"errors"
	"net/netip"
)

var ErrNeedsLinux = errors.New("Meridian's firewall needs Linux")

// Apply has the same signature as Linux's, which writes iptables rules.
func (f *Firewall) Apply(dnsBridge *string, isolation Isolation) (bool, error) {
	return false, ErrNeedsLinux
}

func (f *Firewall) cut(addresses []netip.Addr) {}

func (f *Firewall) write(isolation Isolation) error {
	return ErrNeedsLinux
}
