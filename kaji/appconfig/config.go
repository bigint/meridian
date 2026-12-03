// Package appconfig is the in-memory shape of one app's deploy: kaji node
// builds a Config from each unit Meridian sends and hands it to the deployer.
package appconfig

import (
	"slices"
	"strings"
	"time"
)

// Config is one app's deploy configuration.
type Config struct {
	App         string
	Image       string // no tag or digest: the version is the tag
	Destination string
	Roles       []Role
	Env         Env
	Registry    Registry
	Volumes     []string
	Labels      map[string]string
}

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

// RunsOn reports whether the role runs on host.
func (r Role) RunsOn(host string) bool { return slices.Contains(r.Hosts, host) }

// Hosts is every server a role runs on, unique, in role order.
func (c *Config) Hosts() []string {
	var out []string
	for _, r := range c.Roles {
		for _, h := range r.Hosts {
			if !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	return out
}

// SecretRef splits an env.secret entry: NAME is the variable the container
// gets, and its value is read from Kaji's environment variable SOURCE. A
// plain NAME reads the variable of the same name.
func SecretRef(entry string) (env, source string) {
	env, source, ok := strings.Cut(entry, ":")
	if !ok {
		return env, env
	}
	return env, source
}
