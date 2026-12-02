package appconfig

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	destRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	versionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// SecretRef splits an env.secret entry: NAME is the variable the container
// gets, and its value is read from Kaji's environment variable SOURCE. A
// plain NAME reads the variable of the same name. Spaces are not trimmed; an
// entry with any is invalid.
func SecretRef(entry string) (env, source string) {
	env, source, ok := strings.Cut(entry, ":")
	if !ok {
		return env, env
	}
	return env, source
}

func validSecretRef(entry string) bool {
	env, source := SecretRef(entry)
	return envNameRe.MatchString(env) && envNameRe.MatchString(source)
}

// ValidVersion reports whether v can be used as a version (an image tag and
// part of a container name).
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// Secrets is every secret the config reads from Kaji's environment (env, role
// env, accessory env and the registry password), by source name, sorted and
// unique.
func (c *Config) Secrets() []string {
	set := map[string]bool{}
	add := func(names ...string) {
		for _, n := range names {
			_, source := SecretRef(n)
			set[source] = true
		}
	}
	add(c.Env.Secret...)
	for _, r := range c.Roles {
		add(r.Env.Secret...)
	}
	for _, a := range c.Accessories {
		add(a.Env.Secret...)
	}
	if c.Registry.Password != "" {
		add(c.Registry.Password)
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// AccessoriesOnly reports whether the config runs only accessories: no roles,
// so no app image to deploy.
func (c *Config) AccessoriesOnly() bool {
	return len(c.Roles) == 0 && len(c.Accessories) > 0
}

// Hostnames is every public hostname Torii serves for this app, unique, in
// config order.
func (c *Config) Hostnames() []string {
	var all []string
	for _, r := range c.Roles {
		if r.HTTP != nil {
			all = append(all, r.HTTP.Hosts...)
		}
	}
	return unique(all)
}

// Hosts is every server a role runs on, unique, in config order.
func (c *Config) Hosts() []string {
	var all []string
	for _, r := range c.Roles {
		all = append(all, r.Hosts...)
	}
	return unique(all)
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// hasTag reports whether an image reference ends in a tag or digest. A colon
// before the last slash is a registry port, not a tag.
func hasTag(image string) bool {
	last := image[strings.LastIndex(image, "/")+1:]
	return strings.ContainsAny(last, ":@")
}

// validate checks a decoded config and returns the first problem as an
// *Error at the line of the offending key, in the file that wrote it.
func validate(c *Config, t *tree) error {
	fail := func(msg string, keys ...string) error {
		n := t.locate(keys...)
		return &Error{File: t.fileOf(n), Line: n.Line, Message: msg}
	}
	nameProblem := func(what, name string, keys ...string) error {
		if !nameRe.MatchString(name) || len(name) > maxName {
			return fail(fmt.Sprintf("%s name %q must use lowercase letters, digits and dashes, start with a letter or digit, and be at most %d characters", what, name, maxName), keys...)
		}
		return nil
	}

	if err := nameProblem("app", c.App, "app"); err != nil {
		return err
	}
	if len(c.Roles) == 0 && len(c.Accessories) == 0 {
		return fail("needs servers or accessories", "app")
	}
	if len(c.Roles) > 0 && c.Image == "" {
		return fail("image is required", "image")
	}
	if c.Image != "" && hasTag(c.Image) {
		return fail(fmt.Sprintf("image %q must not have a tag or digest; the version is the tag", c.Image), "image")
	}
	if err := secretProblem(t, c.Env, "env"); err != nil {
		return err
	}
	for _, r := range c.Roles {
		if err := nameProblem("role", r.Name, "servers", r.Name); err != nil {
			return err
		}
		if err := secretProblem(t, r.Env, "servers", r.Name, "env"); err != nil {
			return err
		}
		if len(r.Hosts) == 0 {
			return fail(fmt.Sprintf("role %q needs hosts", r.Name), "servers", r.Name)
		}
		if r.HTTP != nil && len(r.HTTP.Hosts) == 0 {
			return fail(fmt.Sprintf("role %q has http, so it needs at least one host in http.hosts", r.Name), "servers", r.Name, "http")
		}
		if r.HTTP != nil && r.Port == 0 {
			return fail(fmt.Sprintf("role %q has http, so it needs the port the app listens on", r.Name), "servers", r.Name)
		}
	}
	for _, a := range c.Accessories {
		if err := nameProblem("accessory", a.Name, "accessories", a.Name); err != nil {
			return err
		}
		if a.Image == "" || !hasTag(a.Image) {
			return fail(fmt.Sprintf("accessory %q image %q needs a tag, such as postgres:17", a.Name, a.Image), "accessories", a.Name, "image")
		}
		if len(a.Hosts) == 0 {
			return fail(fmt.Sprintf("accessory %q needs hosts", a.Name), "accessories", a.Name)
		}
		if slices.Contains(a.Hosts, AllNodes) && !IsTunnelConnector(a.Image) {
			return fail(fmt.Sprintf("accessory %q can't run on every node (%q); name its hosts", a.Name, AllNodes), "accessories", a.Name, "hosts")
		}
		if a.Network != "" {
			if err := nameProblem("network", a.Network, "accessories", a.Name, "network"); err != nil {
				return err
			}
		}
		if err := secretProblem(t, a.Env, "accessories", a.Name, "env"); err != nil {
			return err
		}
	}
	return nil
}

// locate returns the key node at the path of keys, or its nearest ancestor
// when part of the path is absent, or the root.
func (t *tree) locate(keys ...string) *yaml.Node {
	best, cur := t.root, t.root
	for _, k := range keys {
		if cur == nil || cur.Kind != yaml.MappingNode {
			break
		}
		i := find(cur, k)
		if i < 0 {
			break
		}
		best, cur = cur.Content[i], cur.Content[i+1]
	}
	return best
}

// secretProblem checks the env.secret entries of the env mapping at keys,
// and reports the first bad one at its own line.
func secretProblem(t *tree, env Env, keys ...string) error {
	for _, entry := range env.Secret {
		if validSecretRef(entry) {
			continue
		}
		n := t.locate(append(keys, "secret")...)
		if n.Kind == yaml.ScalarNode { // the key; look for the entry in its value
			cur := t.root
			for _, k := range append(keys, "secret") {
				i := find(cur, k)
				if i < 0 {
					break
				}
				cur = cur.Content[i+1]
			}
			for _, item := range cur.Content {
				if item.Value == entry {
					n = item
					break
				}
			}
		}
		return &Error{File: t.fileOf(n), Line: n.Line, Message: fmt.Sprintf("secret %q must be NAME or NAME:SOURCE, each a letter or underscore followed by letters, digits and underscores", entry)}
	}
	return nil
}

// ValidDestination reports whether d is a destination name Kaji accepts:
// lowercase letters, digits, dashes and underscores, starting with a letter
// or digit, at most 40 characters. Unlike app, role and accessory names, a
// destination may hold underscores, as older Meridian configs do.
func ValidDestination(d string) bool {
	return destRe.MatchString(d) && len(d) <= maxName
}

// IsTunnelConnector reports whether image is the cloudflared tunnel
// connector, cloudflare/cloudflared at any tag or digest: the only accessory
// that may run on every node.
func IsTunnelConnector(image string) bool {
	return imageRepository(image) == "cloudflare/cloudflared"
}

// imageRepository is an image reference without its tag or digest and
// without a docker.io prefix.
func imageRepository(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return strings.TrimPrefix(image, "docker.io/")
}
