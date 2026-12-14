package ingest

// From a machine Meridian doesn't control, so what is kept is cut to size and checked.

import (
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

const (
	maxLabels = 32
	maxError  = 1 << 10
)

var states = []string{
	"created",
	"running",
	"paused",
	"restarting",
	"removing",
	"exited",
	"dead",
}

var (
	errNegative = errors.New("sizes and counts can't be negative")
	errNoKind   = errors.New("a container has no kind")
)

// container is never its environment, command or mounts.
type container struct {
	ID         string
	Name       string
	Image      string
	Service    *string
	Version    *string
	Kind       proto.ContainerKind
	State      *string
	Health     *string
	StartedAt  *time.Time
	Deployment *uuid.UUID
}

// snapshot is what is kept of a proto.Snapshot.
type snapshot struct {
	MachineID    string
	Hostname     string
	AgentVersion string
	// The first 32 labels, by key.
	Labels     map[string]string
	Containers []container
	MemoryFree *int64
	// The root filesystem's used and free bytes.
	Disk    *[2]int64
	Collect map[proto.Table]proto.SourceHealth
}

// keep cuts what the agent sent to size; its sizes and counts are never negative, and each
// container has a kind.
func keep(sent proto.Snapshot) (snapshot, error) {
	snap := snapshot{
		MachineID:    strings.TrimSpace(first(sent.MachineID, 128)),
		Hostname:     strings.TrimSpace(first(sent.Hostname, 255)),
		AgentVersion: first(sent.AgentVersion, 64),
		Labels:       map[string]string{},
	}
	if host := sent.Host; host != nil {
		used, total := host.MemoryUsed, host.MemoryTotal
		if used < 0 || total < 0 {
			return snapshot{}, errNegative
		}
		if total > 0 && used <= total {
			free := total - used
			snap.MemoryFree = &free
		}
		if host.DiskUsed != nil && host.DiskFree != nil {
			if *host.DiskUsed < 0 || *host.DiskFree < 0 {
				return snapshot{}, errNegative
			}
			snap.Disk = &[2]int64{*host.DiskUsed, *host.DiskFree}
		}
	}
	if len(sent.Collect) > 0 {
		snap.Collect = map[proto.Table]proto.SourceHealth{}
		for table, health := range sent.Collect {
			if health.RowsDropped1h < 0 {
				return snapshot{}, errNegative
			}
			if health.LastError != nil {
				cut := first(*health.LastError, maxError)
				health.LastError = &cut
			}
			snap.Collect[table] = health
		}
	}
	for i, key := range slices.Sorted(maps.Keys(sent.Labels)) {
		if i == maxLabels {
			break
		}
		snap.Labels[first(key, 64)] = first(sent.Labels[key], 128)
	}
	for _, c := range sent.Containers {
		if c.Kind == "" {
			return snapshot{}, errNoKind
		}
		snap.Containers = append(snap.Containers, keepContainer(c))
	}
	return snap, nil
}

func keepContainer(sent proto.Container) container {
	c := container{
		ID:      first(sent.ID, 64),
		Name:    first(sent.Name, 255),
		Image:   first(sent.Image, 255),
		Service: given(sent.Service, 128),
		Version: given(sent.Version, 128),
		Kind:    sent.Kind,
		Health:  given(sent.Health, 16),
	}
	if slices.Contains(states, sent.State) {
		c.State = &sent.State
	}
	if sent.StartedAt != nil {
		if at, err := time.Parse(time.RFC3339, *sent.StartedAt); err == nil {
			c.StartedAt = &at
		}
	}
	if sent.Kind == proto.ContainerKindApp {
		c.Deployment = sent.Deployment
	}
	return c
}

// problems is what is wrong with the snapshot; the token is checked separately, against the store.
func (s snapshot) problems() []string {
	var problems []string
	if s.MachineID == "" {
		problems = append(problems, "Machine can't be blank")
	}
	if s.Hostname == "" {
		problems = append(problems, "Hostname can't be blank")
	} else if !isHost(s.Hostname) {
		problems = append(problems, "Hostname must be a host name")
	}
	return problems
}

// location is the place the lat and lng labels give, when both are there and on the globe.
func (s snapshot) location() (lat, lng float64, ok bool) {
	number := func(key string) (float64, bool) {
		text, ok := s.Labels[key]
		if !ok {
			return 0, false
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return 0, false
		}
		return n, true
	}
	lat, ok = number("lat")
	if !ok {
		return 0, 0, false
	}
	lng, ok = number("lng")
	if !ok {
		return 0, 0, false
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return 0, 0, false
	}
	return lat, lng, true
}

func isHost(host string) bool {
	if len(host) < 1 || len(host) > 253 || !isAlphanumeric(host[0]) {
		return false
	}
	for i := 1; i < len(host); i++ {
		b := host[i]
		if !isAlphanumeric(b) && b != '.' && b != '_' && b != ':' && b != '-' {
			return false
		}
	}
	return true
}

func isAlphanumeric(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// given is the first n characters of s, or nil when that is blank.
func given(s *string, n int) *string {
	if s == nil {
		return nil
	}
	cut := first(*s, n)
	if strings.TrimSpace(cut) == "" {
		return nil
	}
	return &cut
}

// first is the first n characters of s.
func first(s string, n int) string {
	count := 0
	for at := range s {
		if count == n {
			return s[:at]
		}
		count++
	}
	return s
}
