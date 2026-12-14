package agent

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

type cpuTimes struct {
	Busy  uint64
	Total uint64
}

// splitLines are text's lines, without their `\n` or `\r\n` ends.
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

func satAdd(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

// parseStat: guest time is already inside user.
func parseStat(text string) (cpuTimes, uint32, error) {
	var times *cpuTimes
	var cores uint32
	for _, line := range splitLines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		name := fields[0]
		if name != "cpu" {
			if _, err := strconv.ParseUint(name[3:], 10, 32); err == nil {
				cores++
			}
			continue
		}
		var total, idle uint64
		for i, field := range fields[1:min(len(fields), 9)] {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuTimes{}, 0, errors.New("stat: a cpu time is not a number")
			}
			total = satAdd(total, value)
			if i == 3 || i == 4 {
				idle = satAdd(idle, value)
			}
		}
		busy := uint64(0)
		if total > idle {
			busy = total - idle
		}
		times = &cpuTimes{Busy: busy, Total: total}
	}
	if times == nil || cores == 0 {
		return cpuTimes{}, 0, errors.New("stat: no cpu lines")
	}
	return *times, cores, nil
}

// parseMeminfo is `MemTotal - MemAvailable` and `MemTotal`, in bytes.
func parseMeminfo(text string) (uint64, uint64, error) {
	var total, available *uint64
	for _, line := range splitLines(text) {
		name, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		var slot **uint64
		switch name {
		case "MemTotal":
			slot = &total
		case "MemAvailable":
			slot = &available
		default:
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, 0, errors.New("meminfo: a size is not a number")
		}
		bytes := uint64(math.MaxUint64)
		if kb <= math.MaxUint64/1024 {
			bytes = kb * 1024
		}
		*slot = &bytes
	}
	if total == nil || available == nil || *available > *total {
		return 0, 0, errors.New("meminfo: MemTotal/MemAvailable missing or inconsistent")
	}
	return *total - *available, *total, nil
}

func parseLoadavg(text string) (float64, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return 0, errors.New("loadavg: bad value")
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	// Also rejects NaN, which JSON can't carry.
	if err != nil || !(load >= 0) || math.IsInf(load, 0) {
		return 0, errors.New("loadavg: bad value")
	}
	return load, nil
}

// skippedInterfaces are links whose bytes cross a physical interface too, or never leave the
// host.
var skippedInterfaces = [4]string{"docker", "veth", "br-", "wg"}

func parseNetDev(text string) (uint64, uint64, error) {
	var rx, tx uint64
	found := false
	for _, line := range splitLines(text) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" || skippedInterface(name) {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		received, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, 0, errors.New("net/dev: a counter is not a number")
		}
		sent, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return 0, 0, errors.New("net/dev: a counter is not a number")
		}
		rx = satAdd(rx, received)
		tx = satAdd(tx, sent)
		found = true
	}
	if !found {
		return 0, 0, errors.New("net/dev: no interfaces")
	}
	return rx, tx, nil
}

func skippedInterface(name string) bool {
	for _, prefix := range skippedInterfaces {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
