package proto

import (
	"net/netip"
	"time"
)

// Socket is the proxy's control socket: meridian-node shares this directory with the proxy's
// container through a volume.
const Socket = "/run/meridian-proxy/control.sock"

// InstanceEnv holds a fresh id per proxy, so meridian-node knows which of old and new holds the
// socket.
const InstanceEnv = "MERIDIAN_PROXY_INSTANCE"

const (
	// DrainTimeout: the proxy answers a deploy or remove only once old requests finish, or this
	// passes.
	DrainTimeout  = 30 * time.Second
	ShutdownGrace = 30 * time.Second
	// StopTimeout is the grace plus a few seconds to write the last log lines.
	StopTimeout = 35 * time.Second
)

type Routes = map[string][]string

// Peers: until set, the peer listener trusts no peer's forwarding headers.
type Peers = []netip.Addr

// Peering replaces all its fields as a whole.
type Peering struct {
	Routes Routes  `json:"routes"`
	Peers  Peers   `json:"peers"`
	Region *string `json:"region,omitzero"`
	// This server's name.
	Name string `json:"name,omitempty"`
	// This server's id, answered on EdgeHealthPath.
	Server string `json:"server,omitempty"`
	// Meridian's own address, which answers ACME challenges.
	Meridian string `json:"meridian,omitempty"`
	// Whether this server takes visitors on ports 80 and 443.
	Public bool `json:"public,omitempty"`
	// What it answers DNS for; nil when it isn't a nameserver.
	Nameserver *Nameserver `json:"nameserver,omitzero"`
}

type Service struct {
	Name   string   `json:"name"`
	Target string   `json:"target"`
	Hosts  []string `json:"hosts"`
}

// DeployRequest durations are in milliseconds.
type DeployRequest struct {
	Target string   `json:"target"`
	Hosts  []string `json:"hosts"`
	// Starts with `/`; without one, a connect is the health check.
	HealthPath      *string `json:"health_path,omitzero"`
	HealthTimeoutMs int64   `json:"health_timeout_ms"`
	// Once it passes, the service is never switched to this target.
	WaitMs int64 `json:"wait_ms"`
}

type ErrorBody struct {
	Error string `json:"error"`
}
