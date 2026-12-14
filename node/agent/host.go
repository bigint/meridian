package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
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

type hostSample struct {
	CPUCores    float64
	Cores       uint32
	MemoryUsed  int64
	MemoryTotal int64
	Load1       float64
	DiskUsed    *int64
}

// hostMetrics: CPU is a rate, so it keeps the previous reading.
type hostMetrics struct {
	Prev *cpuTimes
}

func newHostMetrics() *hostMetrics {
	return &hostMetrics{}
}

func (h *hostMetrics) Reset() {
	h.Prev = nil
	if times, _, err := readStat(); err == nil {
		h.Prev = &times
	}
}

func (h *hostMetrics) Sample() (hostSample, bool) {
	cur, cores, err := readStat()
	if err != nil {
		h.Prev = nil
		return hostSample{}, false
	}
	prev := h.Prev
	h.Prev = &cur
	if prev == nil {
		return hostSample{}, false
	}
	meminfo, err := readProc("meminfo")
	if err != nil {
		return hostSample{}, false
	}
	memoryUsed, memoryTotal, err := parseMeminfo(meminfo)
	if err != nil {
		return hostSample{}, false
	}
	loadavg, err := readProc("loadavg")
	if err != nil {
		return hostSample{}, false
	}
	load1, err := parseLoadavg(loadavg)
	if err != nil {
		return hostSample{}, false
	}

	cpuCores := 0.0
	if cur.Total > prev.Total && cur.Busy >= prev.Busy {
		busy := float64(cur.Busy-prev.Busy) / float64(cur.Total-prev.Total)
		cpuCores = docker.RoundTo(busy*float64(cores), 3)
	}
	sample := hostSample{
		CPUCores:    cpuCores,
		Cores:       cores,
		MemoryUsed:  wireInt64(memoryUsed),
		MemoryTotal: wireInt64(memoryTotal),
		Load1:       load1,
	}
	if used, err := rootDiskUsed(hostDiskPath); err == nil {
		diskUsed := wireInt64(used)
		sample.DiskUsed = &diskUsed
	}
	return sample, true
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
	memory := proto.HostMemory{MemoryUsed: wireInt64(used), MemoryTotal: wireInt64(total)}
	if diskUsed, diskFree, err := rootDiskSpace(hostDiskPath); err == nil {
		usedBytes, freeBytes := wireInt64(diskUsed), wireInt64(diskFree)
		memory.DiskUsed = &usedBytes
		memory.DiskFree = &freeBytes
	}
	return memory, true
}

func readProc(name string) (string, error) {
	path := filepath.Join(client.HostProc, name)
	text, err := os.ReadFile(path)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(text), nil
}

// wireInt64 is a byte count as the wire carries it.
func wireInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}
