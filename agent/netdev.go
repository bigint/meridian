package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// The host's network counters. /host/proc/net is a link to self/net, which is
// the agent's own network namespace (it is not on the host network), so the
// host's init process (pid 1) is read: its namespace is the host's. There is
// no fallback to net/dev: the agent's own bridge interface, reported as the
// host's traffic, would be wrong without looking wrong.
const netDevPath = "1/net/dev"

// netDevSkipped are interface name prefixes that are not the host's own
// traffic: loopback, and Docker, container, bridge and WireGuard links, whose
// bytes cross a physical interface too (or never leave the host).
var netDevSkipped = []string{"docker", "veth", "br-", "wg"}

// readNet sums the received and sent bytes of the host's interfaces.
func (h *hostMetrics) readNet() (rx, tx uint64, err error) {
	data, err := readLimited(filepath.Join(h.proc, netDevPath), maxProcFile)
	if err != nil {
		return 0, 0, err
	}
	return parseNetDev(string(data))
}

// parseNetDev reads /proc/net/dev: two header lines, then per interface
// "name: rx_bytes rx_packets … (8 receive fields) tx_bytes …".
func parseNetDev(data string) (rx, tx uint64, err error) {
	var found bool
	for line := range strings.Lines(data) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue // a header line
		}
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" || skippedInterface(name) {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		r, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("net/dev %s: %w", name, err)
		}
		t, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("net/dev %s: %w", name, err)
		}
		rx += r
		tx += t
		found = true
	}
	if !found {
		return 0, 0, fmt.Errorf("net/dev: no interfaces")
	}
	return rx, tx, nil
}

func skippedInterface(name string) bool {
	for _, p := range netDevSkipped {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
