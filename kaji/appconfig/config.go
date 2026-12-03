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

// AllNodes as a host means every server with Meridian's node role.
// ResolveAllNodes turns it into a host list before a deploy: the server's
// own name on a node, nothing elsewhere.
const AllNodes = "*"

// Role is a group of containers of one app that run on the same hosts.
type Role struct {
	Name  string
	Hosts []string
	Port  int // the port the app listens on in its container
	Cmd   []string
	HTTP  *HTTP // nil: Torii does not route to this role
	Env   Env
	// Restart is Docker's restart policy for the role's containers, as
	// docker run --restart takes it: "no", "always" or "on-failure:10".
	// Empty means unless-stopped.
	Restart string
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

// ResolveAllNodes replaces AllNodes in every role's and accessory's hosts
// with host when the server is a node, and drops it otherwise, so RunsOn and
// RunHost see "*" nowhere after it. kaji node calls it on each unit's config,
// and Meridian on the config it builds the unit from.
func (c *Config) ResolveAllNodes(host string, node bool) {
	resolve := func(hosts []string) []string {
		if !slices.Contains(hosts, AllNodes) {
			return hosts
		}
		out := make([]string, 0, len(hosts))
		for _, h := range hosts {
			switch {
			case h != AllNodes:
				out = append(out, h)
			case node && !slices.Contains(hosts, host):
				out = append(out, host)
			}
		}
		return out
	}
	for i := range c.Roles {
		c.Roles[i].Hosts = resolve(c.Roles[i].Hosts)
	}
	for i := range c.Accessories {
		c.Accessories[i].Hosts = resolve(c.Accessories[i].Hosts)
	}
}

func runsOn(hosts []string, host string) bool {
	return slices.Contains(hosts, host) || slices.Contains(hosts, AllNodes)
}
