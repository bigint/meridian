package appconfig

import (
	"slices"
	"strings"
)

// RoleSecrets is every secret the roles on host read, by source name, sorted
// and unique: the app's env, those roles' env, and the registry password when
// a registry server is set. It is empty when no role runs on host.
func (c *Config) RoleSecrets(host string) []string {
	if !c.hasRoleOn(host) {
		return []string{}
	}
	entries := slices.Clone(c.Env.Secret)
	for _, r := range c.Roles {
		if slices.Contains(r.Hosts, host) {
			entries = append(entries, r.Env.Secret...)
		}
	}
	names := sources(entries)
	if c.Registry.Server != "" && c.Registry.Password != "" {
		names = append(names, c.Registry.Password)
	}
	return sortedUnique(names)
}

// AccessorySecrets is every secret accessory a reads, by source name, sorted
// and unique: its env, and the registry password when it logs in to the app's
// registry.
func (c *Config) AccessorySecrets(a Accessory) []string {
	names := sources(a.Env.Secret)
	if c.AccessoryUsesRegistry(a) && c.Registry.Password != "" {
		names = append(names, c.Registry.Password)
	}
	return sortedUnique(names)
}

// HostSecrets is every secret what runs on host reads, by source name, sorted
// and unique: RoleSecrets(host) and AccessorySecrets of each accessory there.
func (c *Config) HostSecrets(host string) []string {
	names := c.RoleSecrets(host)
	for _, a := range c.Accessories {
		if slices.Contains(a.Hosts, host) {
			names = append(names, c.AccessorySecrets(a)...)
		}
	}
	return sortedUnique(names)
}

// AccessoryUsesRegistry reports whether accessory a's image is pulled with
// the app's registry login: only when the image comes from the app's registry.
func (c *Config) AccessoryUsesRegistry(a Accessory) bool {
	return c.Registry.Server != "" && registryHost(a.Image) == c.Registry.Server
}

// registryHost is the registry an image reference is pulled from. The first
// path element names one only if it looks like a host, as Docker decides.
func registryHost(image string) string {
	first, _, ok := strings.Cut(image, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return first
	}
	return "docker.io"
}

func (c *Config) hasRoleOn(host string) bool {
	return slices.ContainsFunc(c.Roles, func(r Role) bool { return slices.Contains(r.Hosts, host) })
}

// sources is the source names of env.secret entries.
func sources(entries []string) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		_, source := SecretRef(e)
		out = append(out, source)
	}
	return out
}

func sortedUnique(names []string) []string {
	out := slices.Clone(names)
	if out == nil {
		out = []string{}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
