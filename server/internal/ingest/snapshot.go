// Package ingest takes agents' snapshots: it validates them in the request,
// queues them, and applies each one in a write transaction of its own. Agents
// already in the field must keep working unchanged.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxBytes is the largest body accepted, checked before the token.
	MaxBytes = 1 << 20
	// MaxContainers is the most containers one snapshot may list.
	MaxContainers = 2000
	maxLabels     = 32
	maxInterval   = 86400
	// maxCollectBytes is the most of an agent's collect report that is kept.
	maxCollectBytes = 8 << 10
)

// HostFormat is a hostname a snapshot may report: a DNS name or an IP. No
// spaces, quotes, newlines, brackets or commas, since it becomes a server's
// name.
var HostFormat = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)

var (
	states = map[string]bool{"created": true, "running": true, "paused": true, "restarting": true, "removing": true, "exited": true, "dead": true}
	kinds  = map[string]bool{"app": true, "proxy": true}
)

// NotJSON is what the agent is told when its body isn't JSON at all.
const NotJSON = "Body must be JSON"

// ErrNotJSON is a body that isn't JSON at all.
var ErrNotJSON = errors.New("body isn't JSON")

// Container is one container as the snapshot keeps it: only what Meridian
// needs survives, never environment, commands or mounts.
type Container struct {
	ID        string
	Name      string
	Image     string
	Service   string
	Role      string
	Version   string
	Kind      string // app or proxy
	State     string // one of Docker's states, or ""
	Health    string
	StartedAt *time.Time // nil when the agent sent nothing RFC 3339
	// Deployment is the meridian.deployment label of an app container; 0
	// when the agent sent none.
	Deployment int64
}

// Label is one of the server's labels, in the order the agent sent them.
type Label struct{ Key, Value string }

// Snapshot is what one agent saw on one server at one moment, read from the
// agent's JSON.
type Snapshot struct {
	MachineID    string
	Hostname     string
	AgentVersion string
	Interval     int // MERIDIAN_INTERVAL in seconds before jitter; 0 when not sent or out of range
	Truncated    bool
	Labels       []Label
	Containers   []Container
	MemoryFree   *int64 // bytes, from the optional host object; nil when not sent
	// Collect is the agent's report on what it ships, a JSON object as sent;
	// "" when it sent none.
	Collect string

	containersIsList bool
	containersCount  int
	labelsIsObject   bool
}

// Parse reads a snapshot body. A body that is JSON but not an object reads
// as an empty snapshot, which then fails validation.
func Parse(body []byte) (*Snapshot, error) {
	if !json.Valid(body) {
		return nil, ErrNotJSON
	}
	s := &Snapshot{labelsIsObject: true}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return s, nil // valid JSON, but not an object
	}

	s.MachineID = first(text(top["machine_id"]), 128)
	s.MachineID = strings.TrimSpace(s.MachineID)
	s.Hostname = strings.TrimSpace(first(text(top["hostname"]), 255))
	s.AgentVersion = first(text(top["agent_version"]), 64)
	s.Truncated = bytes.Equal(bytes.TrimSpace(top["truncated"]), []byte("true"))
	s.Interval = interval(top["interval_seconds"])

	if raw, ok := top["labels"]; ok && !isNull(raw) {
		labels, isObject := orderedObject(raw)
		s.labelsIsObject = isObject
		for _, kv := range labels {
			if len(s.Labels) == maxLabels {
				break
			}
			s.Labels = append(s.Labels, Label{Key: first(kv.key, 64), Value: first(text(kv.value), 128)})
		}
	}

	if raw, ok := top["collect"]; ok && len(raw) <= maxCollectBytes {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil && obj != nil {
			s.Collect = string(raw)
		}
	}

	// "host" is optional: agents that send it say how much memory is free,
	// which placement reads.
	var host struct {
		MemoryUsed  *int64 `json:"memory_used"`
		MemoryTotal *int64 `json:"memory_total"`
	}
	if raw, ok := top["host"]; ok && json.Unmarshal(raw, &host) == nil && host.MemoryUsed != nil && host.MemoryTotal != nil &&
		*host.MemoryTotal > 0 && *host.MemoryUsed >= 0 && *host.MemoryUsed <= *host.MemoryTotal {
		free := *host.MemoryTotal - *host.MemoryUsed
		s.MemoryFree = &free
	}

	if raw, ok := top["containers"]; ok {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			s.containersIsList = true
			s.containersCount = len(list)
			for _, item := range list {
				if len(s.Containers) == MaxContainers {
					break
				}
				var c map[string]json.RawMessage
				if json.Unmarshal(item, &c) != nil {
					continue // only objects count
				}
				if k := text(c["kind"]); k != "" && !kinds[k] {
					continue // a kind Meridian no longer keeps, from an older agent
				}
				s.Containers = append(s.Containers, container(c))
			}
		}
	}
	return s, nil
}

// Errors returns the reasons the snapshot is refused, or nil. It does not
// check the token: Service does that with the store.
func (s *Snapshot) Errors() []string {
	var errs []string
	if s.MachineID == "" {
		errs = append(errs, "Machine can't be blank")
	}
	if s.Hostname == "" {
		errs = append(errs, "Hostname can't be blank")
	} else if !HostFormat.MatchString(s.Hostname) {
		errs = append(errs, "Hostname must be a host name")
	}
	if !s.containersIsList {
		errs = append(errs, "Containers must be a list")
	}
	if s.containersCount > MaxContainers {
		errs = append(errs, fmt.Sprintf("Containers has more than %d", MaxContainers))
	}
	if !s.labelsIsObject {
		errs = append(errs, "Labels must be an object")
	}
	return errs
}

// Label returns a label's value, or "".
func (s *Snapshot) Label(key string) string {
	for _, l := range s.Labels {
		if l.Key == key {
			return l.Value
		}
	}
	return ""
}

// Location is the server's place from its lat and lng labels, when both are
// numbers in range.
func (s *Snapshot) Location() (lat, lng float64, ok bool) {
	lat, errLat := float(s.Label("lat"))
	lng, errLng := float(s.Label("lng"))
	if errLat != nil || errLng != nil || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return 0, 0, false
	}
	return lat, lng, true
}

func float(v string) (float64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errors.New("not a number")
	}
	return f, nil
}

func container(c map[string]json.RawMessage) Container {
	kind := text(c["kind"])
	if !kinds[kind] {
		kind = "app"
	}
	state := text(c["state"])
	if !states[state] {
		state = ""
	}
	out := Container{
		ID:      first(text(c["id"]), 64),
		Name:    first(text(c["name"]), 255),
		Image:   first(text(c["image"]), 255),
		Service: first(text(c["service"]), 128),
		Role:    first(text(c["role"]), 64),
		Version: first(text(c["version"]), 128),
		Kind:    kind,
		State:   state,
		Health:  first(text(c["health"]), 16),
	}
	if t, err := time.Parse(time.RFC3339Nano, text(c["started_at"])); err == nil {
		t = t.UTC().Truncate(time.Microsecond)
		out.StartedAt = &t
	}
	if n, err := strconv.ParseInt(text(c["deployment"]), 10, 64); err == nil && n > 0 && kind == "app" {
		out.Deployment = n
	}
	return out
}

// interval accepts only an integer literal from 1 to a day: 15.0 is a
// float, and so not an interval.
func interval(raw json.RawMessage) int {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.ContainsAny(raw, ".eE") {
		return 0
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil || n < 1 || n > maxInterval {
		return 0
	}
	return n
}

// text is a JSON value as text: a string as is, a number in its shortest
// form, true or false, and "" for null. Arrays and objects give "", which
// fails any presence check.
func text(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	case 't', 'f':
		return string(raw)
	case 'n', '[', '{':
		return ""
	default:
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return ""
		}
		if i, err := n.Int64(); err == nil {
			return strconv.FormatInt(i, 10)
		}
		if f, err := n.Float64(); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		return n.String()
	}
}

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// first keeps the first n characters (not bytes) of s.
func first(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

type keyValue struct {
	key   string
	value json.RawMessage
}

// orderedObject reads a JSON object's members in the order they were sent,
// since the first 32 labels are the ones kept. ok is false when raw is not
// an object.
func orderedObject(raw json.RawMessage) ([]keyValue, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var out []keyValue
	seen := map[string]int{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return out, true
		}
		key, _ := keyTok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return out, true
		}
		if i, ok := seen[key]; ok {
			out[i].value = value // a repeated key keeps its first place and its last value
			continue
		}
		seen[key] = len(out)
		out = append(out, keyValue{key: key, value: value})
	}
	return out, true
}
