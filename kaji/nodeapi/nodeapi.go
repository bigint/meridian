// Package nodeapi is the contract between Meridian and `kaji node`: the
// desired state a server pulls from Meridian, and the reports it sends back.
// Both sides import it, so it depends only on the standard library.
package nodeapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Unit statuses reported by a node.
const (
	StatusApplying  = "applying"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusRemoved   = "removed"
)

// MaxKeyBytes is the longest unit key Meridian takes in a report.
const MaxKeyBytes = 100

// MaxErrorBytes is the most of a UnitReport's Error a node sends; longer
// errors are truncated by the node.
const MaxErrorBytes = 4 << 10

// Desired is what a server should be running, as served by GET /agent/desired.
type Desired struct {
	Revision string  `json:"revision"` // sha256 of the mesh, tunnel, routes, units and remove; also the ETag
	Mesh     Mesh    `json:"mesh"`
	Tunnel   *Tunnel `json:"tunnel,omitempty"` // nil: no tunnel connector on this server
	// Routes is where each domain served on another node goes: that node's
	// Torii, at its mesh listener. A request for one can reach this node
	// through the shared tunnel.
	Routes map[string][]string `json:"routes,omitempty"`
	Units  []Unit              `json:"units"`
	Remove []string            `json:"remove"` // unit keys
}

// ToriiMeshPort is Torii's mesh listener, where other nodes' Torii send the
// requests for this node's services. It serves only this node's own.
const ToriiMeshPort = 8081

// Tunnel is the one Cloudflare Tunnel every node runs a connector of, beside
// Torii on the meridian network. Cloudflare holds its configuration, which
// sends every request to Torii's tunnel listener on whichever node it
// reached.
type Tunnel struct {
	Token string `json:"token"`
}

// Mesh is this server's place on Meridian's WireGuard mesh.
type Mesh struct {
	Address    string `json:"address"`     // "10.210.0.5/16"
	Subnet     string `json:"subnet"`      // "10.211.3.0/24"; "" on a server that runs no units
	ListenPort int    `json:"listen_port"` // 51820
	Peers      []Peer `json:"peers"`
}

// Peer is another server on the mesh.
type Peer struct {
	PublicKey  string   `json:"public_key"`
	Endpoint   string   `json:"endpoint"`    // "<public ip>:51820"
	AllowedIPs []string `json:"allowed_ips"` // its /32 mesh address, plus its subnet if any
}

// Unit is one replica of a service, resolved by Meridian: everything kaji
// node needs to run it.
type Unit struct {
	Key         string            `json:"key"` // svc-<service>-0
	Project     int64             `json:"project"`
	Service     int64             `json:"service"`
	Deployment  int64             `json:"deployment"`
	Image       string            `json:"image"` // repo:tag, as built
	Command     []string          `json:"command,omitempty"`
	Env         map[string]string `json:"env"`
	Port        int               `json:"port"`
	Domains     []string          `json:"domains"`
	HealthPath  string            `json:"health_path,omitempty"`
	Restart     Restart           `json:"restart"`
	Fingerprint string            `json:"fingerprint"` // Fingerprint(u) with this field empty
}

// Restart is a unit's restart policy. Policy is "no", "on-failure" or
// "always"; MaxRetries counts only with "on-failure".
type Restart struct {
	Policy     string `json:"policy"`
	MaxRetries int    `json:"max_retries"`
}

// Report is what a node sends to POST /agent/reports.
type Report struct {
	Units []UnitReport `json:"units"`
	// Torii is this node's Torii mesh listener, "<ip>:8081" on its container
	// subnet; empty while it has no Torii.
	Torii string `json:"torii,omitempty"`
}

// UnitReport is a node's status for one unit.
type UnitReport struct {
	Key         string    `json:"key"`
	Deployment  int64     `json:"deployment"`
	Fingerprint string    `json:"fingerprint"`
	Status      string    `json:"status"`          // applying | succeeded | failed | removed
	Error       string    `json:"error,omitempty"` // at most 4 KiB
	At          time.Time `json:"at"`
}

// Fingerprint returns the sha256 hex of the unit's JSON with Fingerprint
// emptied. encoding/json sorts map keys, so map order cannot change it.
func Fingerprint(u Unit) string {
	u.Fingerprint = ""
	b, err := json.Marshal(u)
	if err != nil {
		// Unit holds only strings, integers, slices and maps of strings;
		// Marshal cannot fail on it.
		panic("nodeapi: marshal unit: " + err.Error())
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Revision returns the sha256 hex that identifies a Desired. Units are taken
// in key order and removals sorted, so the order they arrive in does not
// matter. Each entry is written with a tag and NUL/newline separators, so
// no two different sets of entries produce the same input.
func Revision(d Desired) string {
	units := make([]Unit, len(d.Units))
	copy(units, d.Units)
	sort.Slice(units, func(i, j int) bool { return units[i].Key < units[j].Key })

	removes := make([]string, len(d.Remove))
	copy(removes, d.Remove)
	sort.Strings(removes)

	var sb strings.Builder
	mesh, err := json.Marshal(d.Mesh)
	if err != nil {
		panic("nodeapi: marshal mesh: " + err.Error())
	}
	sb.WriteString("mesh\x00" + string(mesh) + "\n")
	if d.Tunnel != nil {
		sum := sha256.Sum256([]byte(d.Tunnel.Token))
		sb.WriteString("tunnel\x00" + hex.EncodeToString(sum[:]) + "\n")
	}
	hosts := make([]string, 0, len(d.Routes))
	for h := range d.Routes {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		sb.WriteString("route\x00" + h + "\x00" + strings.Join(d.Routes[h], ",") + "\n")
	}
	for _, u := range units {
		fp := u.Fingerprint
		if fp == "" {
			fp = Fingerprint(u)
		}
		sb.WriteString("unit\x00" + u.Key + "\x00" + fp + "\n")
	}
	for _, k := range removes {
		sb.WriteString("remove\x00" + k + "\n")
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

// JoinRequest is what a new server sends to POST /agent/join, with the
// one-use join token from the line Meridian showed.
type JoinRequest struct {
	Token       string `json:"token"`
	Hostname    string `json:"hostname"`
	MachineID   string `json:"machine_id"`
	PublicIP    string `json:"public_ip"`
	WGPublicKey string `json:"wg_public_key"`
}

// JoinResult is Meridian's answer to a join: the server's ID and agent
// token, the roles it was given and its address on the mesh.
type JoinResult struct {
	ServerID    int64    `json:"server_id"`
	AgentToken  string   `json:"agent_token"`
	Roles       []string `json:"roles"`
	MeshAddress string   `json:"mesh_address"`
	// Subnet is a node's container subnet, which its meridian network
	// uses; empty for a server that isn't a node.
	Subnet string `json:"subnet,omitempty"`
}

// BuildJob is one build a builder claimed: a deployment's commit to build
// and push as Image.
type BuildJob struct {
	ID           int64  `json:"id"` // deployment id
	Repo         string `json:"repo"`
	Commit       string `json:"commit"`
	RootDir      string `json:"root_dir"`
	BuildCommand string `json:"build_command"`
	StartCommand string `json:"start_command"`
	Image        string `json:"image"` // <registry>/<project>-<service>:d<id>
}

// BuildResult is how a build ended: the pushed image's digest, or an error.
type BuildResult struct {
	Digest string `json:"digest"`
	Error  string `json:"error,omitempty"`
}
