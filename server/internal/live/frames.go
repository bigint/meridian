package live

import (
	"encoding/json"
	"math"
	"regexp"
)

// The contract's limits: see docs/reference/agent-protocol.mdx.
const (
	maxContainers = 500
	maxLines      = 1000
	maxTime       = 40
	maxMessage    = 8192 + 1 // the agent cuts at 8192 bytes and adds an ellipsis
	maxReason     = 80
	// Backlog is how many past lines a new logs reader asks each container for.
	Backlog = 200
	// MaxPlacements is the most containers one page reads at once.
	MaxPlacements = 20
)

var (
	containerID   = regexp.MustCompile(`\A[0-9a-f]{12,64}\z`)
	hostKeys      = []string{"cpu_cores", "cores", "memory_used", "memory_total", "load1", "disk_used", "disk_total"}
	containerKeys = []string{"cpu_cores", "memory_used", "memory_limit", "net_rx", "net_tx", "disk_read", "disk_write"}
)

// numbers keeps only keys whose values are finite numbers of zero or more.
func numbers(raw map[string]json.RawMessage, keys []string) map[string]float64 {
	out := map[string]float64{}
	for _, k := range keys {
		v, ok := raw[k]
		if !ok {
			continue
		}
		var f float64
		if json.Unmarshal(v, &f) != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			continue
		}
		out[k] = f
	}
	return out
}

// ParseStats is the boundary for a stats frame: only the contract's keys come
// out, as finite non-negative numbers. ok is false for anything not a frame.
func ParseStats(data map[string]json.RawMessage) (map[string]any, bool) {
	if data == nil {
		return nil, false
	}
	var list []json.RawMessage
	_ = json.Unmarshal(data["containers"], &list)
	containers := []map[string]any{}
	for _, raw := range list {
		if len(containers) == maxContainers {
			break
		}
		var c map[string]json.RawMessage
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		var id string
		if json.Unmarshal(c["id"], &id) != nil || !containerID.MatchString(id) {
			continue
		}
		entry := map[string]any{"id": id}
		for k, v := range numbers(c, containerKeys) {
			entry[k] = v
		}
		containers = append(containers, entry)
	}
	frame := map[string]any{"containers": containers}
	var host map[string]json.RawMessage
	if json.Unmarshal(data["host"], &host) == nil {
		if h := numbers(host, hostKeys); len(h) > 0 {
			frame["host"] = h
		}
	}
	return frame, true
}

// Line is one log line as the contract has it.
type Line struct {
	T string `json:"t"`
	S string `json:"s"`
	M string `json:"m"`
}

// Batch is a log batch after the boundary.
type Batch struct {
	Container string `json:"container"`
	Lines     []Line `json:"lines,omitempty"`
	Backlog   bool   `json:"backlog,omitempty"`
	Dropped   int    `json:"dropped,omitempty"`
	Ended     bool   `json:"ended,omitempty"`
	Off       bool   `json:"off,omitempty"`
	Refused   string `json:"refused,omitempty"`
}

// ParseLogs is the boundary for a logs frame: lines that break the contract
// are dropped one by one, and a batch that says nothing is no batch.
func ParseLogs(data map[string]json.RawMessage) (Batch, bool) {
	var b Batch
	if json.Unmarshal(data["container"], &b.Container) != nil || !containerID.MatchString(b.Container) {
		return Batch{}, false
	}
	var list []json.RawMessage
	_ = json.Unmarshal(data["lines"], &list)
	for i, raw := range list {
		if i == maxLines {
			break
		}
		var l map[string]json.RawMessage
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		var line Line
		if json.Unmarshal(l["s"], &line.S) != nil || (line.S != "out" && line.S != "err") {
			continue
		}
		if json.Unmarshal(l["t"], &line.T) != nil || len([]rune(line.T)) > maxTime {
			continue
		}
		if json.Unmarshal(l["m"], &line.M) != nil || len([]rune(line.M)) > maxMessage {
			continue
		}
		b.Lines = append(b.Lines, line)
	}
	isTrue := func(k string) bool { return string(data[k]) == "true" }
	b.Backlog, b.Ended, b.Off = isTrue("backlog"), isTrue("ended"), isTrue("off")
	var dropped float64
	if json.Unmarshal(data["dropped"], &dropped) == nil && dropped > 0 && dropped == math.Trunc(dropped) {
		b.Dropped = int(dropped)
	}
	var refused string
	if json.Unmarshal(data["refused"], &refused) == nil && refused != "" && len([]rune(refused)) <= maxReason {
		b.Refused = refused
	}
	if len(b.Lines) == 0 && b.Dropped == 0 && !b.Ended && !b.Off && b.Refused == "" {
		return Batch{}, false
	}
	return b, true
}
