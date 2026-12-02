// Package kamalimport converts a Kamal deploy.yml into a Kaji config. It is
// the one place that knows the Kamal format; whatever it cannot carry over is
// reported as a warning rather than guessed at.
package kamalimport

import (
	"bytes"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Convert reads a Kamal config and returns the Kaji config, plus one warning
// per piece of the source that is not in the output. A file that is not YAML
// even after dropping ERB values is an error.
func Convert(src []byte) (out []byte, warnings []string, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, nil, fmt.Errorf("not valid YAML (ERB in keys or structure? remove the ERB tags first): %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("expected a mapping at the top of the file")
	}
	c := &converter{}
	root := resolve(doc.Content[0])
	c.dropERB(root, "")
	res := c.convert(root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(res); err != nil {
		return nil, nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), c.warnings, nil
}

type converter struct {
	warnings []string
	app      string // the source's service, for naming volumes
}

// resolve returns n with every alias replaced by a copy of what it points to
// and every merge key (<<) folded into its mapping, so anchors such as
// x-replica: &replica reach the entries that use them. Keys written in the
// mapping win over merged ones, as in YAML.
func resolve(n *yaml.Node) *yaml.Node {
	switch n.Kind {
	case yaml.AliasNode:
		return resolve(n.Alias)
	case yaml.SequenceNode:
		cp := *n
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, v := range n.Content {
			cp.Content[i] = resolve(v)
		}
		return &cp
	case yaml.MappingNode:
		cp := *n
		cp.Content = nil
		var merged []*yaml.Node
		own := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Tag != "!!merge" {
				own[n.Content[i].Value] = true
			}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], resolve(n.Content[i+1])
			if k.Tag != "!!merge" {
				cp.Content = append(cp.Content, k, v)
				continue
			}
			sources := []*yaml.Node{v}
			if v.Kind == yaml.SequenceNode {
				sources = v.Content
			}
			for _, src := range sources {
				for j := 0; j+1 < len(src.Content); j += 2 {
					if key := src.Content[j].Value; !own[key] {
						own[key] = true
						merged = append(merged, src.Content[j], src.Content[j+1])
					}
				}
			}
		}
		cp.Content = append(cp.Content, merged...)
		return &cp
	}
	return n
}

func (c *converter) warn(format string, args ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// dropERB removes every scalar that holds an ERB tag, with a warning naming
// its key path.
func (c *converter) dropERB(n *yaml.Node, path string) {
	switch n.Kind {
	case yaml.MappingNode:
		var keep []*yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			p := join(path, k.Value)
			if isERB(k) || isERB(v) {
				c.warn("%s contains ERB and was dropped", p)
				continue
			}
			c.dropERB(v, p)
			keep = append(keep, k, v)
		}
		n.Content = keep
	case yaml.SequenceNode:
		var keep []*yaml.Node
		for i, v := range n.Content {
			p := fmt.Sprintf("%s[%d]", path, i)
			if isERB(v) {
				c.warn("%s contains ERB and was dropped", p)
				continue
			}
			c.dropERB(v, p)
			keep = append(keep, v)
		}
		n.Content = keep
	}
}

func isERB(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "<%")
}

// pair is one key and value of a mapping.
type pair struct {
	key string
	val *yaml.Node
}

func pairs(n *yaml.Node) []pair {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var out []pair
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, pair{n.Content[i].Value, n.Content[i+1]})
	}
	return out
}

func get(n *yaml.Node, key string) *yaml.Node {
	for _, p := range pairs(n) {
		if p.key == key {
			return p.val
		}
	}
	return nil
}

// expectMap returns n when it is a mapping; otherwise it warns and returns nil.
func (c *converter) expectMap(n *yaml.Node, path string) *yaml.Node {
	if n.Kind == yaml.MappingNode {
		return n
	}
	c.warn("%s is not a mapping and was dropped", path)
	return nil
}

// unknown warns about every key of m that is not in known.
func (c *converter) unknown(m *yaml.Node, path string, known ...string) {
next:
	for _, p := range pairs(m) {
		if path == "" && strings.HasPrefix(p.key, "x-") {
			continue // an anchor's home; resolve has copied it where it is used
		}
		for _, k := range known {
			if p.key == k {
				continue next
			}
		}
		c.warn("%s is not converted", join(path, p.key))
	}
}

// strings returns the scalar values of n: a scalar is a list of one.
func (c *converter) strs(n *yaml.Node, path string) []string {
	switch n.Kind {
	case yaml.ScalarNode:
		return []string{n.Value}
	case yaml.SequenceNode:
		var out []string
		for i, v := range n.Content {
			if v.Kind != yaml.ScalarNode {
				c.warn("%s[%d] is not a plain value and was dropped", path, i)
				continue
			}
			out = append(out, v.Value)
		}
		return out
	}
	c.warn("%s is not a list and was dropped", path)
	return nil
}

// hosts returns the host names of n. A tagged host (- web-1: primary) keeps
// its name and loses its tag, with a warning: Kaji has no host tags.
func (c *converter) hosts(n *yaml.Node, path string) []string {
	if n.Kind != yaml.SequenceNode {
		return c.strs(n, path)
	}
	var out []string
	for i, v := range n.Content {
		p := fmt.Sprintf("%s[%d]", path, i)
		switch {
		case v.Kind == yaml.ScalarNode:
			out = append(out, v.Value)
		case v.Kind == yaml.MappingNode && len(v.Content) == 2 && v.Content[0].Kind == yaml.ScalarNode:
			out = append(out, v.Content[0].Value)
			c.warn("%s: tag %s was dropped; Kaji has no host tags, so give the tagged hosts a role of their own", p, tagNames(v.Content[1]))
		default:
			c.warn("%s is not a plain value and was dropped", p)
		}
	}
	return out
}

func tagNames(n *yaml.Node) string {
	if n.Kind == yaml.SequenceNode {
		var names []string
		for _, v := range n.Content {
			names = append(names, v.Value)
		}
		return strings.Join(names, ", ")
	}
	return n.Value
}

// command turns a Kamal command (a string) or a list into an argument list.
func (c *converter) command(n *yaml.Node, path string) []string {
	if n.Kind == yaml.SequenceNode {
		return c.strs(n, path)
	}
	if n.Kind != yaml.ScalarNode {
		c.warn("%s is not a command and was dropped", path)
		return nil
	}
	if strings.ContainsAny(n.Value, `"'\`) {
		c.warn("%s has quoting; check how it was split into arguments", path)
	}
	return strings.Fields(n.Value)
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func lit(tag, v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: v} }

func list(vs []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range vs {
		n.Content = append(n.Content, str(v))
	}
	return n
}

func blockList(vs []string) *yaml.Node {
	n := list(vs)
	n.Style = 0
	return n
}

// out builds a mapping in insertion order.
type out struct{ n *yaml.Node }

func newMap() *out { return &out{&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}} }

func (o *out) set(key string, v *yaml.Node) {
	o.n.Content = append(o.n.Content, str(key), v)
}

func (o *out) empty() bool { return len(o.n.Content) == 0 }

func (c *converter) convert(root *yaml.Node) *yaml.Node {
	res := newMap()
	c.unknown(root, "", "service", "image", "servers", "proxy", "env", "registry", "ssh", "volumes", "labels", "accessories", "deploy_timeout")

	if v := get(root, "service"); v != nil {
		c.app = v.Value
		res.set("app", str(v.Value))
	}
	// A config labelled as running only accessories (Meridian's edge
	// configs) has servers and an image only because Kamal demands them.
	accessoriesOnly := false
	if l := get(root, "labels"); l != nil {
		if k := get(l, "meridian.kind"); k != nil && k.Value == "accessories" {
			accessoriesOnly = true
		}
	}
	switch {
	case accessoriesOnly:
		if get(root, "servers") != nil || get(root, "image") != nil {
			c.warn("servers and image are not converted: the config runs only accessories (meridian.kind: accessories)")
		}
	default:
		if v := get(root, "image"); v != nil {
			res.set("image", str(withRegistry(v.Value, get(root, "registry"))))
		}
		if v := get(root, "servers"); v != nil {
			res.set("servers", c.servers(v, get(root, "proxy"), get(root, "deploy_timeout")))
		} else if get(root, "proxy") != nil {
			c.warn("proxy is not converted: there are no servers to attach it to")
		}
	}
	if v := get(root, "env"); v != nil {
		if e := c.env(v, "env"); e != nil {
			res.set("env", e)
		}
	}
	if v := get(root, "registry"); v != nil {
		if r := c.registry(v); r != nil {
			res.set("registry", r)
		}
	}
	if v := get(root, "ssh"); v != nil {
		if s := c.ssh(v); s != nil {
			res.set("ssh", s)
		}
	}
	if v := get(root, "volumes"); v != nil {
		res.set("volumes", blockList(c.strs(v, "volumes")))
	}
	if v := get(root, "labels"); v != nil {
		if m := c.expectMap(v, "labels"); m != nil {
			l := newMap()
			for _, p := range pairs(m) {
				l.set(p.key, str(p.val.Value))
			}
			res.set("labels", l.n)
		}
	}
	if v := get(root, "accessories"); v != nil {
		if a := c.accessories(v); a != nil {
			res.set("accessories", a)
		}
	}
	return res.n
}

type role struct {
	name  string
	hosts []string
	cmd   []string
	env   *yaml.Node
}

func (c *converter) servers(n, proxy, timeout *yaml.Node) *yaml.Node {
	var roles []role
	switch n.Kind {
	case yaml.SequenceNode:
		roles = append(roles, role{name: "web", hosts: c.hosts(n, "servers")})
	case yaml.MappingNode:
		for _, p := range pairs(n) {
			path := join("servers", p.key)
			r := role{name: p.key}
			switch p.val.Kind {
			case yaml.SequenceNode:
				r.hosts = c.hosts(p.val, path)
			case yaml.MappingNode:
				c.unknown(p.val, path, "hosts", "cmd", "env")
				if h := get(p.val, "hosts"); h != nil {
					r.hosts = c.hosts(h, path+".hosts")
				}
				if cm := get(p.val, "cmd"); cm != nil {
					r.cmd = c.command(cm, path+".cmd")
				}
				if e := get(p.val, "env"); e != nil {
					r.env = c.env(e, path+".env")
				}
			default:
				c.warn("%s is not converted", path)
				continue
			}
			roles = append(roles, r)
		}
	default:
		c.warn("servers is not converted")
	}

	proxied := -1
	for i, r := range roles {
		if r.name == "web" {
			proxied = i
		}
	}
	if proxied < 0 && len(roles) == 1 {
		proxied = 0
	}
	if proxy != nil && proxied < 0 {
		c.warn("proxy is not converted: no web role to attach it to")
	}
	if timeout != nil && (proxy == nil || proxied < 0) {
		c.warn("deploy_timeout is not converted: Kaji's timeout is the http health timeout, and no role has http")
	}

	res := newMap()
	for i, r := range roles {
		m := newMap()
		m.set("hosts", list(r.hosts))
		if i == proxied && proxy != nil {
			c.proxy(proxy, timeout, m)
		}
		if len(r.cmd) > 0 {
			// cmd goes before http, as in the config format.
			insertBefore(m, "http", "cmd", list(r.cmd))
		}
		if r.env != nil {
			m.set("env", r.env)
		}
		res.set(r.name, m.n)
	}
	return res.n
}

// insertBefore adds key before the entry named before, or at the end.
func insertBefore(m *out, before, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.n.Content); i += 2 {
		if m.n.Content[i].Value == before {
			c := append([]*yaml.Node{}, m.n.Content[:i]...)
			c = append(c, str(key), v)
			m.n.Content = append(c, m.n.Content[i:]...)
			return
		}
	}
	m.set(key, v)
}

// proxy writes the proxy settings into the role that runs the proxy: port and
// http, in that order.
func (c *converter) proxy(n, timeout *yaml.Node, role *out) {
	m := c.expectMap(n, "proxy")
	if m == nil {
		return
	}
	c.unknown(m, "proxy", "host", "hosts", "app_port", "ssl", "healthcheck", "logging")

	port := "80"
	if v := get(m, "app_port"); v != nil {
		port = v.Value
	} else {
		c.warn("proxy.app_port is not set; using 80, the default port of the proxied container")
	}
	role.set("port", lit("!!int", port))

	var hosts []string
	if v := get(m, "hosts"); v != nil {
		hosts = append(hosts, c.strs(v, "proxy.hosts")...)
	}
	if v := get(m, "host"); v != nil {
		hosts = append(hosts, c.strs(v, "proxy.host")...)
	}
	if len(hosts) == 0 {
		c.warn("proxy has no host, so the role has no http section")
		if timeout != nil {
			c.warn("deploy_timeout is not converted: Kaji's timeout is the http health timeout, and the role has no http")
		}
		return
	}
	http := newMap()
	http.set("hosts", list(hosts))
	if v := get(m, "ssl"); v != nil {
		http.set("tls", lit("!!bool", boolValue(v.Value)))
	}
	if h := get(m, "healthcheck"); h != nil {
		if hm := c.expectMap(h, "proxy.healthcheck"); hm != nil {
			c.unknown(hm, "proxy.healthcheck", "path")
			if p := get(hm, "path"); p != nil {
				http.set("health_path", str(p.Value))
			}
		}
	}
	if timeout != nil {
		http.set("health_timeout", str(timeout.Value+"s"))
	}
	if l := get(m, "logging"); l != nil {
		if lm := c.expectMap(l, "proxy.logging"); lm != nil {
			c.unknown(lm, "proxy.logging", "request_headers")
			if rh := get(lm, "request_headers"); rh != nil {
				http.set("log_request_headers", list(c.strs(rh, "proxy.logging.request_headers")))
			}
		}
	}
	role.set("http", http.n)
}

func boolValue(s string) string {
	switch strings.ToLower(s) {
	case "true", "yes", "on":
		return "true"
	}
	return "false"
}

// env converts clear and secret. Plain keys beside them are clear values, as
// in the source format.
func (c *converter) env(n *yaml.Node, path string) *yaml.Node {
	m := c.expectMap(n, path)
	if m == nil {
		return nil
	}
	clear := newMap()
	var secret []string
	for _, p := range pairs(m) {
		switch p.key {
		case "clear":
			if cm := c.expectMap(p.val, join(path, "clear")); cm != nil {
				for _, e := range pairs(cm) {
					clear.set(e.key, str(e.val.Value))
				}
			}
		case "secret":
			secret = c.strs(p.val, join(path, "secret"))
		case "tags":
			c.warn("%s is not converted: Kaji has no host tags; give each tag a role of its own with its own env", join(path, "tags"))
		default:
			clear.set(p.key, str(p.val.Value))
		}
	}
	if clear.empty() && len(secret) == 0 {
		return nil
	}
	res := newMap()
	if !clear.empty() {
		res.set("clear", clear.n)
	}
	if len(secret) > 0 {
		res.set("secret", list(secret))
	}
	return res.n
}

// withRegistry is the image as Kaji pulls it. Kamal pulls
// registry.server/image, Kaji the image as written, so the server goes in
// front of an image that doesn't already name a registry.
func withRegistry(image string, registry *yaml.Node) string {
	server := ""
	if s := get(registry, "server"); s != nil {
		server = s.Value
	}
	switch server {
	case "", "docker.io", "index.docker.io", "registry-1.docker.io":
		return image
	}
	if first, _, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return image
	}
	return server + "/" + image
}

func (c *converter) registry(n *yaml.Node) *yaml.Node {
	m := c.expectMap(n, "registry")
	if m == nil {
		return nil
	}
	c.unknown(m, "registry", "server", "username", "password")
	res := newMap()
	if v := get(m, "server"); v != nil {
		res.set("server", str(v.Value))
	}
	if v := get(m, "username"); v != nil {
		if v.Kind == yaml.ScalarNode {
			res.set("username", str(v.Value))
		} else {
			c.warn("registry.username is not converted: it names a secret in the source")
		}
	}
	if v := get(m, "password"); v != nil {
		switch names := c.strs(v, "registry.password"); {
		case v.Kind != yaml.SequenceNode:
			c.warn("registry.password is a literal value and was not copied; name a secret instead")
		case len(names) == 1:
			res.set("password", str(names[0]))
		case len(names) > 1:
			c.warn("registry.password names several secrets; Kaji takes one")
		}
	}
	return res.n
}

func (c *converter) ssh(n *yaml.Node) *yaml.Node {
	m := c.expectMap(n, "ssh")
	if m == nil {
		return nil
	}
	c.unknown(m, "ssh", "user", "port")
	res := newMap()
	if v := get(m, "user"); v != nil {
		res.set("user", str(v.Value))
	}
	if v := get(m, "port"); v != nil {
		res.set("port", lit("!!int", v.Value))
	}
	if res.empty() {
		return nil
	}
	return res.n
}

func (c *converter) accessories(n *yaml.Node) *yaml.Node {
	m := c.expectMap(n, "accessories")
	if m == nil {
		return nil
	}
	res := newMap()
	for _, p := range pairs(m) {
		if p.key == "meridian_docker" || p.key == "meridian_agent" {
			c.warn("accessory %s is Meridian's old agent and was dropped; install the agent with its own config (see Agents)", p.key)
			continue
		}
		path := join("accessories", p.key)
		am := c.expectMap(p.val, path)
		if am == nil {
			continue
		}
		c.unknown(am, path, "image", "host", "hosts", "port", "env", "volumes", "cmd", "directories")
		a := newMap()
		if v := get(am, "image"); v != nil {
			a.set("image", str(v.Value))
		}
		var hosts []string
		if v := get(am, "hosts"); v != nil {
			hosts = append(hosts, c.hosts(v, path+".hosts")...)
		}
		if v := get(am, "host"); v != nil {
			hosts = append(hosts, c.strs(v, path+".host")...)
		}
		if len(hosts) > 0 {
			a.set("hosts", list(hosts))
		}
		if v := get(am, "port"); v != nil {
			a.set("ports", list(c.strs(v, path+".port")))
		}
		if v := get(am, "cmd"); v != nil {
			if cmd := c.command(v, path+".cmd"); len(cmd) > 0 {
				a.set("cmd", list(cmd))
			}
		}
		if v := get(am, "env"); v != nil {
			if e := c.env(v, path+".env"); e != nil {
				a.set("env", e)
			}
		}
		var volumes []string
		if v := get(am, "volumes"); v != nil {
			volumes = c.strs(v, path+".volumes")
		}
		// Kamal keeps a directory under the accessory's own folder on the
		// host; Kaji has named volumes, so the data starts empty.
		if v := get(am, "directories"); v != nil {
			for _, d := range c.strs(v, path+".directories") {
				name, target, ok := strings.Cut(d, ":")
				if !ok {
					c.warn("%s.directories entry %q has no target and was dropped", path, d)
					continue
				}
				volumes = append(volumes, c.app+"-"+p.key+"-"+strings.Trim(name, "/")+":"+target)
			}
			c.warn("%s.directories became named volumes; copy existing data into them before switching", path)
		}
		if len(volumes) > 0 {
			a.set("volumes", blockList(volumes))
		}
		res.set(p.key, a.n)
	}
	if res.empty() {
		return nil
	}
	return res.n
}
