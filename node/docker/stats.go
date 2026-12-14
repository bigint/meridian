package docker

import (
	"math"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

// statsSample is the part of one of Docker's stats samples that is read.
type statsSample struct {
	Read     string `json:"read"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IOServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

type Counters struct {
	At        time.Time
	CPUNs     int64
	MemUsed   int64
	MemLimit  int64
	NetRx     int64
	NetTx     int64
	DiskRead  int64
	DiskWrite int64
}

// countersOf is none for a sample without a time, which a stopped container sends last.
func countersOf(sample statsSample) (Counters, bool) {
	at, err := time.Parse(time.RFC3339, sample.Read)
	if err != nil || at.Year() <= 1 {
		return Counters{}, false
	}
	memory := sample.MemoryStats
	memUsed := memory.Usage
	// As the docker CLI does: droppable page cache isn't in use (v1 total_inactive_file, v2
	// inactive_file).
	inactive, ok := memory.Stats["total_inactive_file"]
	if !ok {
		inactive, ok = memory.Stats["inactive_file"]
	}
	if ok && inactive < memUsed {
		memUsed -= inactive
	}
	var netRx, netTx uint64
	for _, net := range sample.Networks {
		netRx = saturatingAdd(netRx, net.RxBytes)
		netTx = saturatingAdd(netTx, net.TxBytes)
	}
	var diskRead, diskWrite uint64
	for _, entry := range sample.BlkioStats.IOServiceBytesRecursive {
		switch {
		case strings.EqualFold(entry.Op, "read"):
			diskRead = saturatingAdd(diskRead, entry.Value)
		case strings.EqualFold(entry.Op, "write"):
			diskWrite = saturatingAdd(diskWrite, entry.Value)
		}
	}
	return Counters{
		At:        at,
		CPUNs:     signed(sample.CPUStats.CPUUsage.TotalUsage),
		MemUsed:   signed(memUsed),
		MemLimit:  signed(memory.Limit),
		NetRx:     signed(netRx),
		NetTx:     signed(netTx),
		DiskRead:  signed(diskRead),
		DiskWrite: signed(diskWrite),
	}, true
}

func saturatingAdd(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

// signed holds a counter past int64's range at its largest.
func signed(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// Since is the rates from prev to c; none when no time passed between them.
func (c Counters) Since(prev Counters) (Rates, bool) {
	seconds := c.At.Sub(prev.At).Seconds()
	if seconds <= 0 {
		return Rates{}, false
	}
	// A counter that went down was reset: the container restarted.
	rate := func(cur, prev int64) float64 {
		if cur < prev {
			return 0
		}
		return float64(cur-prev) / seconds
	}
	return Rates{
		CPUCores:    RoundTo(rate(c.CPUNs, prev.CPUNs)/1e9, 3),
		MemoryUsed:  c.MemUsed,
		MemoryLimit: c.MemLimit,
		NetRx:       RoundTo(rate(c.NetRx, prev.NetRx), 1),
		NetTx:       RoundTo(rate(c.NetTx, prev.NetTx), 1),
		DiskRead:    RoundTo(rate(c.DiskRead, prev.DiskRead), 1),
		DiskWrite:   RoundTo(rate(c.DiskWrite, prev.DiskWrite), 1),
	}, true
}

type Rates struct {
	CPUCores    float64
	MemoryUsed  int64
	MemoryLimit int64
	NetRx       float64
	NetTx       float64
	DiskRead    float64
	DiskWrite   float64
}

// Frame leaves the disk rates out: only the history rows carry them.
func (r Rates) Frame(id string) proto.ContainerStats {
	return proto.ContainerStats{
		ID:          id,
		CPUCores:    r.CPUCores,
		MemoryUsed:  r.MemoryUsed,
		MemoryLimit: r.MemoryLimit,
		NetRx:       r.NetRx,
		NetTx:       r.NetTx,
	}
}

func RoundTo(v float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(v*scale) / scale
}
