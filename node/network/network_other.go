//go:build !linux

package network

import (
	"errors"
	"net/netip"
)

var errNeedsLinux = errors.New("Meridian's firewall needs Linux")

func (f *Firewall) Apply(dns bool, isolation Isolation) (bool, error) {
	return false, errNeedsLinux
}

func (f *Firewall) cut(addresses []netip.Addr) {}

func (f *Firewall) write(isolation Isolation) error {
	return errNeedsLinux
}
