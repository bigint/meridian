package appconfig

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	defaultHealthPath    = "/up"
	defaultHealthTimeout = 30 * time.Second
	defaultSSHUser       = "root"
	defaultSSHPort       = 22
	maxName              = 40
)

// shape describes the keys a mapping may hold. each, when set, is the shape
// of every value in a mapping whose keys are free (role and accessory names).
type shape struct {
	keys map[string]*shape
	each *shape
}

var (
	leaf     = &shape{}
	envShape = &shape{keys: map[string]*shape{"clear": leaf, "secret": leaf}}

	rootShape = &shape{keys: map[string]*shape{
		"app":   leaf,
		"image": leaf,
		"servers": {each: &shape{keys: map[string]*shape{
			"hosts": leaf,
			"port":  leaf,
			"cmd":   leaf,
			"http": {keys: map[string]*shape{
				"hosts":               leaf,
				"tls":                 leaf,
				"health_path":         leaf,
				"health_timeout":      leaf,
				"log_request_headers": leaf,
			}},
			"env": envShape,
		}}},
		"env":      envShape,
		"registry": {keys: map[string]*shape{"server": leaf, "username": leaf, "password": leaf}},
		"ssh":      {keys: map[string]*shape{"user": leaf, "port": leaf, "known_hosts": leaf}},
		"volumes":  leaf,
		"labels":   leaf,
		"accessories": {each: &shape{keys: map[string]*shape{
			"image":   leaf,
			"hosts":   leaf,
			"ports":   leaf,
			"cmd":     leaf,
			"env":     envShape,
			"volumes": leaf,
			"network": leaf,
		}}},
	}}
)

type rawConfig struct {
	App         string            `yaml:"app"`
	Image       string            `yaml:"image"`
	Servers     yaml.Node         `yaml:"servers"`
	Env         rawEnv            `yaml:"env"`
	Registry    Registry          `yaml:"registry"`
	SSH         rawSSH            `yaml:"ssh"`
	Volumes     []string          `yaml:"volumes"`
	Labels      map[string]string `yaml:"labels"`
	Accessories yaml.Node         `yaml:"accessories"`
}

type rawSSH struct {
	User       string `yaml:"user"`
	Port       int    `yaml:"port"`
	KnownHosts string `yaml:"known_hosts"`
}

type rawEnv struct {
	Clear  map[string]string `yaml:"clear"`
	Secret []string          `yaml:"secret"`
}

type rawRole struct {
	Hosts []string  `yaml:"hosts"`
	Port  int       `yaml:"port"`
	Cmd   []string  `yaml:"cmd"`
	HTTP  yaml.Node `yaml:"http"`
	Env   rawEnv    `yaml:"env"`
}

type rawHTTP struct {
	Hosts             []string  `yaml:"hosts"`
	TLS               bool      `yaml:"tls"`
	HealthPath        string    `yaml:"health_path"`
	HealthTimeout     yaml.Node `yaml:"health_timeout"`
	LogRequestHeaders []string  `yaml:"log_request_headers"`
}

type rawAccessory struct {
	Image   string   `yaml:"image"`
	Hosts   []string `yaml:"hosts"`
	Ports   []string `yaml:"ports"`
	Cmd     []string `yaml:"cmd"`
	Env     rawEnv   `yaml:"env"`
	Volumes []string `yaml:"volumes"`
	Network string   `yaml:"network"`
}

// Load reads the base config at path from files, which maps repo-relative
// paths to contents, then merges the destination's overlay over it when
// destination is not empty (config/shop.yml and "production" give
// config/shop.production.yml), and validates the result.
func Load(files map[string]string, path, destination string) (*Config, error) {
	base, err := readTree(files, path)
	if err != nil {
		return nil, err
	}
	root := base
	if destination != "" {
		if !nameRe.MatchString(destination) || len(destination) > maxName {
			return nil, &Error{File: path, Message: fmt.Sprintf("invalid destination %q: use lowercase letters, digits and dashes, at most %d characters", destination, maxName)}
		}
		over, err := readTree(files, overlayPath(path, destination))
		if err != nil {
			return nil, err
		}
		root = merge(base, over)
	}
	cfg, err := decodeConfig(root)
	if err != nil {
		return nil, err
	}
	cfg.Destination = destination
	if err := validate(cfg, root); err != nil {
		return nil, err
	}
	return cfg, nil
}

// overlayPath names the overlay of the config at path: the same directory
// and extension, with the destination after the base name.
func overlayPath(path, destination string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + "." + destination + ext
}

// readTree parses one file, stamps every node with its file name, and checks
// the file on its own so errors name the right file and line.
func readTree(files map[string]string, path string) (*tree, error) {
	src, ok := files[path]
	if !ok {
		return nil, &Error{File: path, Message: "file not found"}
	}
	n, err := parse(path, src)
	if err != nil {
		return nil, err
	}
	if err := checkNodes(path, n); err != nil {
		return nil, err
	}
	if err := checkKeys(path, n, rootShape); err != nil {
		return nil, err
	}
	t := &tree{root: n, file: map[*yaml.Node]string{}, path: path}
	t.mark(n, path)
	if _, err := decodeConfig(t); err != nil {
		return nil, err
	}
	return t, nil
}

// decodeConfig turns a node tree into a Config, with defaults applied.
func decodeConfig(t *tree) (*Config, error) {
	var raw rawConfig
	if err := decode(t.path, t.root, &raw); err != nil {
		return nil, err
	}
	cfg := &Config{
		App:      raw.App,
		Image:    raw.Image,
		Env:      Env(raw.Env),
		Registry: raw.Registry,
		SSH:      SSH(raw.SSH),
		Volumes:  raw.Volumes,
		Labels:   raw.Labels,
	}
	if cfg.SSH.User == "" {
		cfg.SSH.User = defaultSSHUser
	}
	if cfg.SSH.Port == 0 {
		cfg.SSH.Port = defaultSSHPort
	}
	if err := eachEntry(t, &raw.Servers, func(name string, n *yaml.Node) error {
		var r rawRole
		if err := decode(t.fileOf(n), n, &r); err != nil {
			return err
		}
		role := Role{Name: name, Hosts: r.Hosts, Port: r.Port, Cmd: r.Cmd, Env: Env(r.Env)}
		if r.HTTP.Kind != 0 { // present, even when empty
			var h rawHTTP
			if err := decode(t.fileOf(&r.HTTP), &r.HTTP, &h); err != nil {
				return err
			}
			role.HTTP = &HTTP{
				Hosts: h.Hosts, TLS: h.TLS, HealthPath: h.HealthPath,
				HealthTimeout: defaultHealthTimeout, LogRequestHeaders: h.LogRequestHeaders,
			}
			if role.HTTP.HealthPath == "" {
				role.HTTP.HealthPath = defaultHealthPath
			}
			if n := &h.HealthTimeout; n.Kind != 0 && n.Tag != "!!null" {
				d, err := time.ParseDuration(n.Value)
				if err != nil || d <= 0 {
					return &Error{File: t.fileOf(n), Line: n.Line, Message: fmt.Sprintf("health_timeout must be a duration such as 30s, got %q", n.Value)}
				}
				role.HTTP.HealthTimeout = d
			}
		}
		cfg.Roles = append(cfg.Roles, role)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := eachEntry(t, &raw.Accessories, func(name string, n *yaml.Node) error {
		var a rawAccessory
		if err := decode(t.fileOf(n), n, &a); err != nil {
			return err
		}
		cfg.Accessories = append(cfg.Accessories, Accessory{
			Name: name, Image: a.Image, Hosts: a.Hosts, Ports: a.Ports,
			Cmd: a.Cmd, Env: Env(a.Env), Volumes: a.Volumes, Network: a.Network,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return cfg, nil
}

// parse reads src into a node tree, so later errors can name a line.
func parse(path, src string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, wrap(path, err)
	}
	if len(doc.Content) == 0 {
		return nil, &Error{File: path, Message: "file is empty"}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, &Error{File: path, Line: root.Line, Message: "expected a mapping at the top level"}
	}
	return root, nil
}

// checkNodes fails on YAML features the format does not have: aliases and
// merge keys (the format is plain YAML, so overlays and key checks are
// exact), and a key repeated within one mapping.
func checkNodes(path string, n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &Error{File: path, Line: n.Line, Message: "YAML aliases are not supported; write the value out"}
	}
	seen := map[string]bool{}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			if c.Tag == "!!merge" {
				return &Error{File: path, Line: c.Line, Message: "YAML merge keys (<<) are not supported; write the keys out"}
			}
			if seen[c.Value] {
				return &Error{File: path, Line: c.Line, Message: fmt.Sprintf("duplicate key %q", c.Value)}
			}
			seen[c.Value] = true
		}
		if err := checkNodes(path, c); err != nil {
			return err
		}
	}
	return nil
}

// checkKeys fails on the first key that is not in s, in file order.
func checkKeys(path string, n *yaml.Node, s *shape) error {
	if n.Kind != yaml.MappingNode || (s.keys == nil && s.each == nil) {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		sub := s.each
		if s.each == nil {
			var known bool
			if sub, known = s.keys[k.Value]; !known {
				return &Error{File: path, Line: k.Line, Message: fmt.Sprintf("unknown key %q", k.Value)}
			}
		}
		if err := checkKeys(path, v, sub); err != nil {
			return err
		}
	}
	return nil
}

// eachEntry calls fn for each name/value pair of a mapping node, in file
// order. A zero node (key absent) has no entries.
func eachEntry(t *tree, n *yaml.Node, fn func(name string, v *yaml.Node) error) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return &Error{File: t.fileOf(n), Line: n.Line, Message: "expected a mapping"}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if err := fn(n.Content[i].Value, n.Content[i+1]); err != nil {
			return err
		}
	}
	return nil
}

func decode(path string, n *yaml.Node, v any) error {
	if err := n.Decode(v); err != nil {
		return wrap(path, err)
	}
	return nil
}

var lineRe = regexp.MustCompile(`line (\d+): `)

// wrap turns a YAML library error into an *Error, taking the line from the
// library's message.
func wrap(path string, err error) *Error {
	var msgs []string
	if te, ok := err.(*yaml.TypeError); ok {
		msgs = te.Errors
	} else {
		msgs = []string{strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	msg := msgs[0]
	e := &Error{File: path}
	if m := lineRe.FindStringSubmatchIndex(msg); m != nil {
		e.Line, _ = strconv.Atoi(msg[m[2]:m[3]])
		msg = msg[:m[0]] + msg[m[1]:]
	}
	e.Message = strings.TrimPrefix(msg, "yaml: ")
	return e
}
