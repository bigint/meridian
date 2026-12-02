package appconfig

import (
	"fmt"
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
	Hosts []string `yaml:"hosts"`
	Port  int      `yaml:"port"`
	Cmd   []string `yaml:"cmd"`
	HTTP  *struct {
		Hosts             []string      `yaml:"hosts"`
		TLS               bool          `yaml:"tls"`
		HealthPath        string        `yaml:"health_path"`
		HealthTimeout     time.Duration `yaml:"health_timeout"`
		LogRequestHeaders []string      `yaml:"log_request_headers"`
	} `yaml:"http"`
	Env rawEnv `yaml:"env"`
}

type rawAccessory struct {
	Image   string   `yaml:"image"`
	Hosts   []string `yaml:"hosts"`
	Ports   []string `yaml:"ports"`
	Cmd     []string `yaml:"cmd"`
	Env     rawEnv   `yaml:"env"`
	Volumes []string `yaml:"volumes"`
}

// Load reads the base config at path from files, which maps repo-relative
// paths to contents. Destination overlays are not applied yet.
func Load(files map[string]string, path, destination string) (*Config, error) {
	src, ok := files[path]
	if !ok {
		return nil, &Error{File: path, Message: "file not found"}
	}
	root, err := parse(path, src)
	if err != nil {
		return nil, err
	}
	if err := checkKeys(path, root, rootShape); err != nil {
		return nil, err
	}

	var raw rawConfig
	if err := decode(path, root, &raw); err != nil {
		return nil, err
	}
	cfg := &Config{
		App:         raw.App,
		Image:       raw.Image,
		Destination: destination,
		Env:         Env(raw.Env),
		Registry:    raw.Registry,
		SSH:         SSH(raw.SSH),
		Volumes:     raw.Volumes,
		Labels:      raw.Labels,
	}
	if cfg.SSH.User == "" {
		cfg.SSH.User = defaultSSHUser
	}
	if cfg.SSH.Port == 0 {
		cfg.SSH.Port = defaultSSHPort
	}
	if err := eachEntry(path, &raw.Servers, func(name string, n *yaml.Node) error {
		var r rawRole
		if err := decode(path, n, &r); err != nil {
			return err
		}
		role := Role{Name: name, Hosts: r.Hosts, Port: r.Port, Cmd: r.Cmd, Env: Env(r.Env)}
		if h := r.HTTP; h != nil {
			role.HTTP = &HTTP{
				Hosts: h.Hosts, TLS: h.TLS, HealthPath: h.HealthPath,
				HealthTimeout: h.HealthTimeout, LogRequestHeaders: h.LogRequestHeaders,
			}
			if role.HTTP.HealthPath == "" {
				role.HTTP.HealthPath = defaultHealthPath
			}
			if role.HTTP.HealthTimeout == 0 {
				role.HTTP.HealthTimeout = defaultHealthTimeout
			}
		}
		cfg.Roles = append(cfg.Roles, role)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := eachEntry(path, &raw.Accessories, func(name string, n *yaml.Node) error {
		var a rawAccessory
		if err := decode(path, n, &a); err != nil {
			return err
		}
		cfg.Accessories = append(cfg.Accessories, Accessory{
			Name: name, Image: a.Image, Hosts: a.Hosts, Ports: a.Ports,
			Cmd: a.Cmd, Env: Env(a.Env), Volumes: a.Volumes,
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
func eachEntry(path string, n *yaml.Node, fn func(name string, v *yaml.Node) error) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return &Error{File: path, Line: n.Line, Message: "expected a mapping"}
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
