package model

import (
	"time"

	"github.com/google/uuid"
)

// LogSource is one container of a view. A tone (0 to 7) stays the same while the set doesn't change.
type LogSource struct {
	ID uuid.UUID `json:"id"`
	// As its agent reported it; stored log rows keep its first 12 characters as replica.
	ContainerID string `json:"container_id"`
	Label       string `json:"label"`
	Server      string `json:"server"`
	// Such as `web`; the container's own name when it runs no service.
	Name string `json:"name"`
	Tone int    `json:"tone"`
}

// LogStream is which lines a log view shows: containers' logs or the proxy's requests.
type LogStream string

const (
	LogStreamLogs    LogStream = "logs"
	LogStreamTraffic LogStream = "traffic"
)

type LogPlacement struct {
	ContainerID string `json:"container_id"`
	// From the meridian.deployment label; null when the container has none.
	DeploymentID *uuid.UUID `json:"deployment_id"`
	Name         string     `json:"name"`
	State        *string    `json:"state"`
	Health       *string    `json:"health"`
	Image        *string    `json:"image"`
	StartedAt    *time.Time `json:"started_at"`
	Running      bool       `json:"running"`
	Server       NamedRef   `json:"server"`
	Service      *NamedRef  `json:"service"`
}

type LogView struct {
	Stream  LogStream   `json:"stream"`
	Grant   string      `json:"grant"`
	Sources []LogSource `json:"sources"`
	// Containers past the most one page reads at once.
	Hidden int `json:"hidden"`
	// How many days ClickHouse keeps logs.
	LogDays int64 `json:"log_days"`
}

type PlacementLogView struct {
	Stream  LogStream   `json:"stream"`
	Grant   string      `json:"grant"`
	Sources []LogSource `json:"sources"`
	// Keyed by the 12-character container id the proxy's request lines carry.
	Targets   StringMap    `json:"targets"`
	Placement LogPlacement `json:"placement"`
}

type TrafficView struct {
	Stream       LogStream   `json:"stream"`
	Grant        string      `json:"grant"`
	Sources      []LogSource `json:"sources"`
	ProxyServers int         `json:"proxy_servers"`
}

// LogContainers hands out no grant, so the page's live refresh can read it freely.
type LogContainers struct {
	// In the view's order.
	IDs []uuid.UUID `json:"ids"`
}
