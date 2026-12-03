package appconfig

import "slices"

// RoleSecrets is every secret the roles on host read, by source name, sorted
// and unique: the app's env, those roles' env, and the registry password when
// a registry server is set. It is empty when no role runs on host.
func (c *Config) RoleSecrets(host string) []string {
	if !slices.ContainsFunc(c.Roles, func(r Role) bool { return r.RunsOn(host) }) {
		return []string{}
	}
	entries := slices.Clone(c.Env.Secret)
	for _, r := range c.Roles {
		if r.RunsOn(host) {
			entries = append(entries, r.Env.Secret...)
		}
	}
	names := make([]string, 0, len(entries)+1)
	for _, e := range entries {
		_, source := SecretRef(e)
		names = append(names, source)
	}
	if c.Registry.Server != "" && c.Registry.Password != "" {
		names = append(names, c.Registry.Password)
	}
	slices.Sort(names)
	return slices.Compact(names)
}
