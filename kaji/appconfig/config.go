// Package appconfig reads a Meridian app's Kaji config: one base YAML file
// per app, with unknown keys and bad values reported by file and line.
package appconfig

import (
	"slices"
	"time"
)

// Config is one app's deploy configuration.
type Config struct {
	App         string
	Image       string // no tag or digest: the version is the tag
	Destination string
	Roles       []Role // in file order
	Env         Env
	Registry    Registry
	SSH         SSH
	Volumes     []string
	Labels      map[string]string
	Accessories []Accessory // in file order
}

// AllNodes as a host means every node: Meridian expands it when it sends a
// config to a node, and only kaji node accepts it.
const AllNodes = "*"

// Role is a group of containers of one app that run on the same hosts.
type Role struct {
	Name  string
	Hosts []string
	Port  int // the port the app listens on in its container
	Cmd   []string
	HTTP  *HTTP // nil: Torii does not route to this role
	Env   Env
}

// HTTP says how Torii routes to a role.
type HTTP struct {
	Hosts             []string
	TLS               bool
	HealthPath        string
	HealthTimeout     time.Duration
	LogRequestHeaders []string
}

// Env is a container's environment: plain values, and the names of secrets
// whose values come from Kaji's own environment.
type Env struct {
	Clear  map[string]string
	Secret []string
}

// Registry is where the image is pulled from. Password is a secret's name.
type Registry struct {
	Server, Username, Password string
}

// SSH is how Kaji reaches the hosts.
type SSH struct {
	User       string
	Port       int
	KnownHosts string // path relative to the repo root; optional
}

// Accessory is a long-lived container, such as a database, that deploys do
// not replace.
type Accessory struct {
	Name, Image string
	Hosts       []string
	Ports       []string
	Cmd         []string
	Env         Env
	Volumes     []string
	// Network is the Docker network the accessory runs on; empty means the
	// default, meridian, which apps share.
	Network string
}

// RunsOn reports whether the role runs on host: it is listed, or "*" is.
func (r Role) RunsOn(host string) bool { return runsOn(r.Hosts, host) }

// RunsOn reports whether the accessory runs on host: it is listed, or "*" is.
func (a Accessory) RunsOn(host string) bool { return runsOn(a.Hosts, host) }

func runsOn(hosts []string, host string) bool {
	return slices.Contains(hosts, host) || slices.Contains(hosts, AllNodes)
}
