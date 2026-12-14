package proto

import (
	"time"

	"github.com/google/uuid"
)

const SnapshotsPath = "/agent/snapshots"

// Interval is how often an agent sends a snapshot.
const Interval = 15 * time.Second

type Snapshot struct {
	AgentVersion string                 `json:"agent_version"`
	MachineID    string                 `json:"machine_id"`
	Hostname     string                 `json:"hostname"`
	Labels       map[string]string      `json:"labels"`
	Containers   []Container            `json:"containers"`
	Collect      map[Table]SourceHealth `json:"collect,omitempty"`
	Host         *HostMemory            `json:"host,omitzero"`
}

type HostMemory struct {
	// `MemTotal - MemAvailable`.
	MemoryUsed  int64 `json:"memory_used"`
	MemoryTotal int64 `json:"memory_total"`
	// The root filesystem's used bytes, and the bytes free to use, as `df` counts them.
	DiskUsed *int64 `json:"disk_used,omitzero"`
	DiskFree *int64 `json:"disk_free,omitzero"`
}

type Container struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Image      string        `json:"image"`
	Service    *string       `json:"service,omitzero"`
	Version    *string       `json:"version,omitzero"`
	Kind       ContainerKind `json:"kind"`
	State      string        `json:"state"`
	Health     *string       `json:"health,omitzero"`
	StartedAt  *string       `json:"started_at,omitzero"`
	Deployment *uuid.UUID    `json:"deployment,omitzero"`
}

type ContainerKind string

const (
	ContainerKindApp   ContainerKind = "app"
	ContainerKindProxy ContainerKind = "proxy"
)

func (k ContainerKind) String() string {
	return string(k)
}

// ParseContainerKind is the kind a word names.
func ParseContainerKind(word string) (ContainerKind, error) {
	switch kind := ContainerKind(word); kind {
	case ContainerKindApp, ContainerKindProxy:
		return kind, nil
	}
	return "", &UnknownWord{Kind: "container kind", Word: word}
}

func (k *ContainerKind) UnmarshalText(text []byte) error {
	kind, err := ParseContainerKind(string(text))
	if err != nil {
		return err
	}
	*k = kind
	return nil
}
