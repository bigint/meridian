package agent

import (
	"os"
	"path/filepath"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	// Bind-mounted from the host, so it sits on the root filesystem.
	hostDiskPath = "/host/etc/hostname"
	// `/host/proc/net` is the agent's own namespace, so read init's; no fallback, as the bridge's
	// would be silently wrong.
	netDev = "1/net/dev"
)

// hostMetrics: CPU is a rate, so it keeps the previous reading.
type hostMetrics struct {
	Prev *cpuTimes
}

// Sample is the host's row, without its stamp and network rates; none for the first reading.
func (h *hostMetrics) Sample() (proto.HostRow, bool) {
	cur, cores, err := readStat()
	if err != nil {
		h.Prev = nil
		return proto.HostRow{}, false
	}
	prev := h.Prev
	h.Prev = &cur
	if prev == nil {
		return proto.HostRow{}, false
	}
	meminfo, err := readProc("meminfo")
	if err != nil {
		return proto.HostRow{}, false
	}
	memoryUsed, memoryTotal, err := parseMeminfo(meminfo)
	if err != nil {
		return proto.HostRow{}, false
	}

	row := proto.HostRow{
		CPUCores: busyCores(*prev, cur, cores),
		Cores:    cores,
		MemUsed:  int64(memoryUsed),
		MemTotal: int64(memoryTotal),
	}
	if used, _, err := rootDiskSpace(hostDiskPath); err == nil {
		diskUsed := int64(used)
		row.DiskUsed = &diskUsed
	}
	return row, true
}

// busyCores is 0 when a counter went backwards, as idle can in an LXC.
func busyCores(prev, cur cpuTimes, cores uint32) float64 {
	prevIdle, curIdle := prev.Total-prev.Busy, cur.Total-cur.Busy
	if cur.Total <= prev.Total || cur.Busy < prev.Busy || curIdle < prevIdle {
		return 0
	}
	busy := float64(cur.Busy-prev.Busy) / float64(cur.Total-prev.Total)
	return docker.RoundTo(busy*float64(cores), 3)
}

func readNet() (uint64, uint64, error) {
	text, err := readProc(netDev)
	if err != nil {
		return 0, 0, err
	}
	return parseNetDev(text)
}

func hostCores() (uint32, bool) {
	_, cores, err := readStat()
	return cores, err == nil
}

func readStat() (cpuTimes, uint32, error) {
	text, err := readProc("stat")
	if err != nil {
		return cpuTimes{}, 0, err
	}
	return parseStat(text)
}

// hostMemory is the host's memory, and its root filesystem's space when that can be read.
func hostMemory() (proto.HostMemory, bool) {
	meminfo, err := readProc("meminfo")
	if err != nil {
		return proto.HostMemory{}, false
	}
	used, total, err := parseMeminfo(meminfo)
	if err != nil {
		return proto.HostMemory{}, false
	}
	memory := proto.HostMemory{MemoryUsed: int64(used), MemoryTotal: int64(total)}
	if diskUsed, diskFree, err := rootDiskSpace(hostDiskPath); err == nil {
		usedBytes, freeBytes := int64(diskUsed), int64(diskFree)
		memory.DiskUsed = &usedBytes
		memory.DiskFree = &freeBytes
	}
	return memory, true
}

func readProc(name string) (string, error) {
	text, err := os.ReadFile(filepath.Join(client.HostProc, name))
	return string(text), err
}
