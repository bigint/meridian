package proto

import (
	"fmt"
	"net/netip"
	"time"

	"github.com/google/uuid"
)

const ReportsPath = "/agent/reports"

// NodePath: `PUT` takes the server's identity and answers its subnet, or 401 once the token's
// server is deleted.
const NodePath = "/agent/node"

// VolumesPath: the old node `PUT`s the volume archive here (or `POST`s `/failed`); the new node
// `GET`s it.
const VolumesPath = "/agent/volumes"

const MaxReportBytes = 1 << 20

// MaxErrorBytes: nodes and builders cut an error to this before they send it.
const MaxErrorBytes = 4 << 10

const (
	PullTimeout      = 10 * time.Minute
	MaxHealthTimeout = 10 * time.Minute
	// UnitTimeout is the pull, the health check, then 3 min for switch, drain and stops; Meridian
	// counts a node busy this long.
	UnitTimeout = PullTimeout + MaxHealthTimeout + 3*time.Minute
)

const ProxyPeerPort = 8081

// RegistryPort is the builder's registry, plain HTTP on its private address.
const RegistryPort = 5000

const PrivateZone = "meridian.internal"

// PrivateDomain is the same in every project: a container only ever resolves its own project's
// copy.
func PrivateDomain(service string) string {
	return service + "." + PrivateZone
}

// VolumeName is the Docker volume of a volume id.
func VolumeName(volume uuid.UUID) string {
	return "meridian-svc-" + volume.String()
}

type Desired struct {
	Revision string              `json:"revision"`
	Server   uuid.UUID           `json:"server"`
	Subnet   *string             `json:"subnet,omitzero"`
	Routes   map[string][]string `json:"routes,omitempty"`
	// Peers whose forwarding headers we trust: subnet routes don't masquerade, so source IPs
	// survive.
	ProxyPeers []netip.Addr `json:"proxy_peers,omitempty"`
	Region     *string      `json:"region,omitzero"`
	// The server's name, which the proxy writes in its trace.
	Name     string                                `json:"name,omitempty"`
	Internal map[uuid.UUID]map[string][]netip.Addr `json:"internal,omitempty"`
	Servers  []netip.Addr                          `json:"servers,omitempty"`
	Subnets  []string                              `json:"subnets,omitempty"`
	Units    []Unit                                `json:"units"`
	Remove   []string                              `json:"remove"`
	// Volumes, by id, to delete once nothing mounts them.
	DropVolumes []uuid.UUID `json:"drop_volumes,omitempty"`
	Exports     []Export    `json:"exports,omitempty"`
	// Takes visitors on ports 80 and 443: an edge with a public address.
	Public bool `json:"public,omitempty"`
	// Edges probe these other edges.
	ProbeTargets []ProbeTarget `json:"probe_targets,omitempty"`
	// What a nameserver edge answers DNS for; nil on any other server.
	Nameserver *Nameserver `json:"nameserver,omitzero"`
	// The certificates an edge serves, by name.
	Certificates []CertRef `json:"certificates,omitempty"`
}

type Export struct {
	Service    uuid.UUID `json:"service"`
	Deployment uuid.UUID `json:"deployment"`
	Upload     bool      `json:"upload"`
	// The volume it sends.
	Volume uuid.UUID `json:"volume"`
}

type Unit struct {
	Key        string    `json:"key"`
	Project    uuid.UUID `json:"project"`
	Service    uuid.UUID `json:"service"`
	Deployment uuid.UUID `json:"deployment"`
	Image      string    `json:"image"`
	// The start command, run in place of the image's entrypoint and command.
	Command    []string          `json:"command,omitempty"`
	Env        map[string]string `json:"env"`
	Port       uint16            `json:"port"`
	Domains    []string          `json:"domains"`
	HealthPath *string           `json:"health_path,omitzero"`
	// In seconds.
	HealthTimeout uint32  `json:"health_timeout"`
	Restart       Restart `json:"restart"`
	PrivateDomain string  `json:"private_domain"`
	// A unit with a volume never runs twice at once: a deploy stops the old container first.
	Volume *string `json:"volume,omitzero"`
	// The volume's id, set with Volume.
	VolumeID *uuid.UUID `json:"volume_id,omitzero"`
	// Not in the fingerprint, so the unit doesn't redeploy once the move is over.
	VolumeFrom    *uuid.UUID    `json:"volume_from,omitzero"`
	MemoryMiB     uint32        `json:"memory_mib"`
	CPUMillicores uint32        `json:"cpu_millicores"`
	RegistryAuth  *RegistryAuth `json:"registry_auth,omitzero"`
	Fingerprint   string        `json:"fingerprint"`
}

// String hides the env values and the registry password, which may be secret.
func (u Unit) String() string {
	// plain has no String method, so Sprintf prints its fields.
	type plain Unit
	u.Env = redactValues(u.Env)
	return fmt.Sprintf("%+v", plain(u))
}

type RegistryAuth struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// String hides the password.
func (a RegistryAuth) String() string {
	return fmt.Sprintf("{Username:%s Password:%s}", a.Username, redacted)
}

type Restart struct {
	Policy RestartPolicy `json:"policy"`
	// 0 means no limit; only `on-failure` uses it.
	MaxRetries uint32 `json:"max_retries"`
}

type RestartPolicy string

const (
	RestartPolicyNo        RestartPolicy = "no"
	RestartPolicyOnFailure RestartPolicy = "on-failure"
	RestartPolicyAlways    RestartPolicy = "always"
)

func (p *RestartPolicy) UnmarshalText(text []byte) error {
	switch word := RestartPolicy(text); word {
	case RestartPolicyNo, RestartPolicyOnFailure, RestartPolicyAlways:
		*p = word
		return nil
	}
	return &UnknownWord{Kind: "restart policy", Word: string(text)}
}

type Report struct {
	Units []UnitReport `json:"units"`
	Proxy *string      `json:"proxy,omitzero"`
	// What units' volumes hold, measured now and then.
	Volumes []VolumeSize `json:"volumes,omitempty"`
	// What probing other edges found since the last report.
	Probes []ProbeResult `json:"probes,omitempty"`
	// False while the node holds units but runs none; nil when it couldn't tell.
	Serves *bool `json:"serves,omitzero"`
}

type VolumeSize struct {
	Key   string `json:"key"`
	Bytes int64  `json:"bytes"`
}

type UnitReport struct {
	Key string `json:"key"`
	// Nil for a removed unit the node never knew.
	Deployment uuid.UUID  `json:"deployment"`
	Status     UnitStatus `json:"status"`
	Error      *string    `json:"error,omitzero"`
	Address    *string    `json:"address,omitzero"`
}

type UnitStatus string

const (
	UnitStatusApplying  UnitStatus = "applying"
	UnitStatusSucceeded UnitStatus = "succeeded"
	UnitStatusFailed    UnitStatus = "failed"
	UnitStatusRemoved   UnitStatus = "removed"
)

func (s UnitStatus) String() string {
	return string(s)
}

func ParseUnitStatus(word string) (UnitStatus, error) {
	switch status := UnitStatus(word); status {
	case UnitStatusApplying, UnitStatusSucceeded, UnitStatusFailed, UnitStatusRemoved:
		return status, nil
	}
	return "", &UnknownWord{Kind: "unit status", Word: word}
}

func (s *UnitStatus) UnmarshalText(text []byte) error {
	status, err := ParseUnitStatus(string(text))
	if err != nil {
		return err
	}
	*s = status
	return nil
}

type JoinRequest struct {
	Token     string   `json:"token"`
	Hostname  string   `json:"hostname"`
	MachineID string   `json:"machine_id"`
	Identity  Identity `json:"identity"`
}

// String hides the token.
func (r JoinRequest) String() string {
	// plain has no String method, so Sprintf prints its fields.
	type plain JoinRequest
	r.Token = redacted
	return fmt.Sprintf("%+v", plain(r))
}

type JoinResult struct {
	ServerID   uuid.UUID `json:"server_id"`
	AgentToken string    `json:"agent_token"`
	// The roles its join token gave it: control, builder or node.
	Roles  []string `json:"roles"`
	Subnet *string  `json:"subnet,omitzero"`
}

// String hides the agent token.
func (r JoinResult) String() string {
	// plain has no String method, so Sprintf prints its fields.
	type plain JoinResult
	r.AgentToken = redacted
	return fmt.Sprintf("%+v", plain(r))
}

// Placed is what `PUT` NodePath answers: the server's subnet, if it is a node.
type Placed struct {
	Subnet *string `json:"subnet,omitzero"`
}
