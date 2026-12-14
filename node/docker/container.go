package docker

import (
	"math"
	"net/netip"
	"time"

	"github.com/moby/moby/api/types/container"
)

// State is a container's state, as Docker names it.
type State string

const (
	StateCreated    State = "created"
	StateRunning    State = "running"
	StatePaused     State = "paused"
	StateRestarting State = "restarting"
	StateRemoving   State = "removing"
	StateExited     State = "exited"
	StateDead       State = "dead"
	StateUnknown    State = "unknown"
)

func stateParse(state string) State {
	switch State(state) {
	case StateCreated, StateRunning, StatePaused, StateRestarting, StateRemoving, StateExited, StateDead:
		return State(state)
	}
	return StateUnknown
}

func (s State) String() string {
	return string(s)
}

// Health is a container's health check, as Docker names it.
type Health string

const (
	HealthStarting  Health = "starting"
	HealthHealthy   Health = "healthy"
	HealthUnhealthy Health = "unhealthy"
)

func (h Health) String() string {
	return string(h)
}

type Summary struct {
	ID        string
	Name      string
	ImageID   string
	State     State
	Labels    map[string]string
	Created   int64
	Addresses map[string]string
}

type Details struct {
	ID   string
	Name string
	// As the container was made from, not its id.
	Image       string
	ImageID     string
	State       State
	Health      *Health
	Restarts    int64
	StartedAt   string
	FinishedAt  string
	Labels      map[string]string
	Restart     Restart
	NetworkMode string
	Addresses   map[string]string
}

func (d Details) Started() (time.Time, bool) {
	return dockerTime(d.StartedAt)
}

func (d Details) Finished() (time.Time, bool) {
	return dockerTime(d.FinishedAt)
}

// Docker writes its zero time, year 1, for never.
func dockerTime(raw string) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil || at.Year() <= 1 {
		return time.Time{}, false
	}
	return at, true
}

// RestartPolicy is when Docker starts a container again, as Docker names it.
type RestartPolicy string

const (
	RestartNo            RestartPolicy = "no"
	RestartAlways        RestartPolicy = "always"
	RestartUnlessStopped RestartPolicy = "unless-stopped"
	RestartOnFailure     RestartPolicy = "on-failure"
)

// Restart is a restart policy; MaxRetries limits RestartOnFailure, 0 for no limit. The zero value
// is RestartNo.
type Restart struct {
	Policy     RestartPolicy
	MaxRetries uint32
}

func (r Restart) policy() container.RestartPolicy {
	switch r.Policy {
	case RestartAlways:
		return container.RestartPolicy{Name: container.RestartPolicyAlways}
	case RestartUnlessStopped:
		return container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}
	case RestartOnFailure:
		return container.RestartPolicy{Name: container.RestartPolicyOnFailure, MaximumRetryCount: int(r.MaxRetries)}
	}
	return container.RestartPolicy{Name: container.RestartPolicyDisabled}
}

func restartParse(policy container.RestartPolicy) Restart {
	switch policy.Name {
	case container.RestartPolicyAlways:
		return Restart{Policy: RestartAlways}
	case container.RestartPolicyUnlessStopped:
		return Restart{Policy: RestartUnlessStopped}
	case container.RestartPolicyOnFailure:
		max := policy.MaximumRetryCount
		if max < 0 || max > math.MaxUint32 {
			max = 0
		}
		return Restart{Policy: RestartOnFailure, MaxRetries: uint32(max)}
	}
	return Restart{Policy: RestartNo}
}

type Spec struct {
	Image string
	// Replaces the image's own when set.
	Entrypoint []string
	Cmd        []string
	Env        []string
	Labels     map[string]string
	Binds      []string
	Network    string
	// Only a network made on a subnet of our own takes one.
	Address *netip.Addr
	Aliases []string
	DNS     []netip.Addr
	Restart Restart
	CapDrop []string
	// Kernel settings of its own network namespace.
	Sysctls     map[string]string
	StopTimeout *time.Duration
	Limits      Limits
	Healthcheck bool
}

type Limits struct {
	// Swap is held to it too, so a container at its limit is killed rather than swapping.
	Memory   *int64
	NanoCPUs *int64
	Pids     *int64
}
