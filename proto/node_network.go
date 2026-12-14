package proto

// Servers reach one another over the operator's own WireGuard network, such as Tailscale or
// NetBird. Each node's containers get a subnet of ContainerRange, routed to that node.

import (
	"net/netip"
	"strings"
)

const ContainerRange = "10.0.0.0/8"

// MTU is under any tunnel's overhead.
const MTU = 1280

type Identity struct {
	// SHA-256 hex of a secret only this machine keeps.
	Key string `json:"key"`
	// Nil for a server that runs alone.
	PrivateAddress *netip.Addr `json:"private_address,omitzero"`
	// The name the installer looked PrivateAddress up by, such as a Tailscale MagicDNS name; nil
	// when it was given the address.
	PrivateName *string `json:"private_name,omitzero"`
}

// Key is a machine key in its one form: 64 hex digits, in lower case.
func Key(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if len(text) != 64 {
		return "", false
	}
	for i := range len(text) {
		if !isHexDigit(text[i]) {
			return "", false
		}
	}
	return strings.ToLower(text), true
}

// PrivateAddress is an IPv4 address a host can hold, outside the containers' range.
func PrivateAddress(ip netip.Addr) (netip.Addr, bool) {
	if !ip.Is4() {
		return netip.Addr{}, false
	}
	b := ip.As4()
	broadcast := b == [4]byte{255, 255, 255, 255}
	documentation := b[0] == 192 && b[1] == 0 && b[2] == 2 ||
		b[0] == 198 && b[1] == 51 && b[2] == 100 ||
		b[0] == 203 && b[1] == 0 && b[2] == 113
	unusable := ip.IsLoopback() || ip.IsUnspecified() || broadcast || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || documentation || b[0] == 0 || b[0] == 10
	if unusable {
		return netip.Addr{}, false
	}
	return ip, true
}

// PrivateName is a DNS host name, in lower case and without a trailing dot.
func PrivateName(text string) (string, bool) {
	name := strings.TrimRight(strings.TrimSpace(text), ".")
	if len(name) > 253 {
		return "", false
	}
	for _, label := range strings.Split(name, ".") {
		if !isHostLabel(label) {
			return "", false
		}
	}
	// Only ASCII is left, so this lowers ASCII alone.
	return strings.ToLower(name), true
}

func isHostLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := range len(label) {
		b := label[i]
		if !isASCIILetter(b) && !isDigit(b) && b != '-' {
			return false
		}
	}
	return true
}

func isHexDigit(b byte) bool {
	return isDigit(b) || 'a' <= b && b <= 'f' || 'A' <= b && b <= 'F'
}

func isDigit(b byte) bool {
	return '0' <= b && b <= '9'
}

func isASCIILetter(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}
