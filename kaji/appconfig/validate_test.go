package appconfig

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const okRole = "servers:\n  web:\n    hosts: [h]\n    port: 3000\n    http:\n      hosts: [x.example.com]\n"

func TestValidate(t *testing.T) {
	long := strings.Repeat("a", 41)
	tests := []struct {
		name, src, want string
		line            int
	}{
		{"image tag", "app: a\nimage: ghcr.io/a/b:1\n" + okRole, "image", 2},
		{"image digest", "app: a\nimage: ghcr.io/a/b@sha256:abc\n" + okRole, "image", 2},
		{"image missing", "app: a\n" + okRole, "image", 0},
		{"no roles", "app: a\nimage: i\n", "servers", 0},
		{"role without hosts", "app: a\nimage: i\nservers:\n  web:\n    port: 1\n", "hosts", 4},
		{"http without port", "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    http:\n      hosts: [x]\n", "port", 4},
		{"http without hosts", "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n      health_path: /up\n", "http.hosts", 7},
		{"http with empty hosts", "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http: {hosts: []}\n", "http.hosts", 7},
		{"bad app", "app: Shop\nimage: i\n" + okRole, "app", 1},
		{"accessory untagged", "app: a\nimage: i\n" + okRole + "accessories:\n  db:\n    image: postgres\n    hosts: [h]\n", "tag", 11},
		{"bad accessory network", "app: a\nimage: i\n" + okRole + "accessories:\n  db:\n    image: p:1\n    hosts: [h]\n    network: Bad_Net\n", "network name", 13},
		{"long role", "app: a\nimage: i\nservers:\n  " + long + ":\n    hosts: [h]\n", "role", 4},
		{"bad accessory name", "app: a\nimage: i\n" + okRole + "accessories:\n  DB:\n    image: p:1\n    hosts: [h]\n", "accessory", 10},
		{"duplicate role", "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n  web:\n    hosts: [h]\n", "duplicate", 6},
		{"duplicate accessory", "app: a\nimage: i\n" + okRole + "accessories:\n  db:\n    image: p:1\n    hosts: [h]\n  db:\n    image: p:1\n    hosts: [h]\n", "duplicate", 13},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(map[string]string{"c.yml": tt.src}, "c.yml", "")
			e := asError(t, err)
			if !strings.Contains(e.Message, tt.want) || e.File != "c.yml" {
				t.Errorf("err = %+v, want message containing %q", e, tt.want)
			}
			if tt.line != 0 && e.Line != tt.line {
				t.Errorf("line = %d, want %d (%v)", e.Line, tt.line, e)
			}
		})
	}
}

func TestValidMinimal(t *testing.T) {
	_, err := Load(map[string]string{"c.yml": "app: a\nimage: localhost:5000/a/b\n" + okRole}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
}

const secretsSrc = `app: a
image: i
servers:
  web:
    hosts: [h1, h2]
    port: 1
    http: {hosts: [x.example.com, y.example.com]}
    env: {secret: [ROLE_S, SHARED]}
  jobs:
    hosts: [h2, h3]
env: {secret: [SHARED, APP_S]}
registry: {password: REG}
accessories:
  db:
    image: p:1
    hosts: [h9]
    env: {secret: [DB_S, SHARED]}
`

func TestSecretsAndHosts(t *testing.T) {
	cfg, err := Load(map[string]string{"c.yml": secretsSrc}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Secrets(), []string{"APP_S", "DB_S", "REG", "ROLE_S", "SHARED"}; !reflect.DeepEqual(got, want) {
		t.Errorf("secrets = %v", got)
	}
	if got, want := cfg.Hostnames(), []string{"x.example.com", "y.example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("hostnames = %v", got)
	}
	if got, want := cfg.Hosts(), []string{"h1", "h2", "h3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("hosts = %v", got)
	}
}

func TestValidVersion(t *testing.T) {
	for _, v := range []string{"v42", "1.2.3", "abc_def", strings.Repeat("a", 128)} {
		if !ValidVersion(v) {
			t.Errorf("%q should be valid", v)
		}
	}
	for _, v := range []string{"", "-x", "a b", strings.Repeat("a", 129)} {
		if ValidVersion(v) {
			t.Errorf("%q should be invalid", v)
		}
	}
}

func TestLoadAccessoryNetwork(t *testing.T) {
	src := "app: edge\naccessories:\n  docker:\n    image: p:1\n    hosts: [h]\n    network: meridian-agent\n  other:\n    image: p:1\n    hosts: [h]\n"
	c, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Accessories[0].Network != "meridian-agent" || c.Accessories[1].Network != "" {
		t.Errorf("networks = %q, %q", c.Accessories[0].Network, c.Accessories[1].Network)
	}
}

func TestLoadAccessoriesOnly(t *testing.T) {
	src := "app: edge\naccessories:\n  tunnel:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [h]\n"
	c, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if !c.AccessoriesOnly() || c.Image != "" {
		t.Errorf("AccessoriesOnly=%v Image=%q", c.AccessoriesOnly(), c.Image)
	}
	full, err := Load(map[string]string{"c.yml": "app: a\nimage: i\n" + okRole}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if full.AccessoriesOnly() {
		t.Error("a config with roles is not accessories-only")
	}
}

func TestLoadNothingToRun(t *testing.T) {
	_, err := Load(map[string]string{"c.yml": "app: x\n"}, "c.yml", "")
	e := asError(t, err)
	if e.Line != 1 || !strings.Contains(e.Message, "needs servers or accessories") {
		t.Errorf("err = %+v", e)
	}
}

const aliasSrc = `app: a
accessories:
  tunnel:
    image: cloudflare/cloudflared:1
    hosts: [h]
    env: {secret: ["TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE", PLAIN]}
`

func TestSecretAlias(t *testing.T) {
	cfg, err := Load(map[string]string{"c.yml": aliasSrc}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Secrets(), []string{"PLAIN", "TUNNEL_TOKEN_EDGE"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Secrets = %v, want %v", got, want)
	}
	for entry, want := range map[string][2]string{
		"TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE": {"TUNNEL_TOKEN", "TUNNEL_TOKEN_EDGE"},
		"PLAIN":                          {"PLAIN", "PLAIN"},
	} {
		if env, source := SecretRef(entry); env != want[0] || source != want[1] {
			t.Errorf("SecretRef(%q) = %q, %q", entry, env, source)
		}
	}
}

func TestSecretBadEntry(t *testing.T) {
	for _, entry := range []string{"A:", ":B", "A:B:C", "1A", "A-B"} {
		src := "app: a\naccessories:\n  db:\n    image: p:1\n    hosts: [h]\n    env:\n      secret:\n        - OK\n        - \"" + entry + "\"\n"
		_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%q: err = %v, want *Error", entry, err)
			continue
		}
		if e.Line != 9 {
			t.Errorf("%q: line = %d, want 9", entry, e.Line)
		}
	}
}

func TestSecretSpacesInvalid(t *testing.T) {
	for _, entry := range []string{" A", "A ", "A: B", "A :B"} {
		src := "app: a\naccessories:\n  db:\n    image: p:1\n    hosts: [h]\n    env: {secret: [\"" + entry + "\"]}\n"
		var e *Error
		if _, err := Load(map[string]string{"c.yml": src}, "c.yml", ""); !errors.As(err, &e) {
			t.Errorf("%q: err = %v, want *Error", entry, err)
		}
	}
}

func TestUnderscoreNamesRejected(t *testing.T) {
	for _, src := range []string{
		"app: my_shop\nimage: i\n",
		"app: shop\nimage: i\nservers:\n  web_1:\n    hosts: [a]\n",
		"app: shop\nimage: i\naccessories:\n  my_db:\n    image: postgres\n    hosts: [a]\n",
	} {
		if _, err := Load(map[string]string{"c.yml": src}, "c.yml", ""); err == nil {
			t.Errorf("accepted:\n%s", src)
		}
	}
}

func TestRoleRunsOnStar(t *testing.T) {
	r := Role{Hosts: []string{"h1"}}
	if !r.RunsOn("h1") || r.RunsOn("h2") {
		t.Errorf("listed host: RunsOn(h1)=%v RunsOn(h2)=%v", r.RunsOn("h1"), r.RunsOn("h2"))
	}
	star := Role{Hosts: []string{AllNodes}}
	if !star.RunsOn("anything") {
		t.Error(`a "*" role runs on every host`)
	}
	a := Accessory{Hosts: []string{AllNodes}}
	if !a.RunsOn("n9") || (Accessory{Hosts: []string{"h1"}}).RunsOn("n9") {
		t.Error("Accessory.RunsOn disagrees with Role.RunsOn")
	}
}

func TestAccessoryStarOnlyForCloudflared(t *testing.T) {
	acc := func(image string) string {
		return "app: edge\naccessories:\n  db:\n    image: " + image + "\n    hosts: [\"*\"]\n"
	}
	for _, image := range []string{"cloudflare/cloudflared:2026.11.0", "docker.io/cloudflare/cloudflared:1"} {
		if _, err := Load(map[string]string{"c.yml": acc(image)}, "c.yml", ""); err != nil {
			t.Errorf("%s: %v", image, err)
		}
	}
	_, err := Load(map[string]string{"c.yml": acc("postgres:17")}, "c.yml", "")
	e := asError(t, err)
	if want := `accessory "db" can't run on every node ("*"); name its hosts`; e.Message != want {
		t.Errorf("message = %q, want %q", e.Message, want)
	}
	if _, err := Load(map[string]string{"c.yml": acc("cloudflare/cloudflared-extra:1")}, "c.yml", ""); err == nil {
		t.Error("a different repository must not pass")
	}
}

func TestIsTunnelConnector(t *testing.T) {
	for image, want := range map[string]bool{
		"cloudflare/cloudflared:2026.11.0":   true,
		"docker.io/cloudflare/cloudflared:1": true,
		"cloudflare/cloudflared@sha256:abc":  true,
		"cloudflare/cloudflared":             true,
		"cloudflare/cloudflared-extra:1":     false,
		"ghcr.io/cloudflare/cloudflared:1":   false,
		"postgres:17":                        false,
	} {
		if got := IsTunnelConnector(image); got != want {
			t.Errorf("IsTunnelConnector(%q) = %v, want %v", image, got, want)
		}
	}
}

func TestResolveAllNodes(t *testing.T) {
	load := func() *Config {
		return &Config{
			Roles:       []Role{{Name: "web", Hosts: []string{AllNodes}}, {Name: "jobs", Hosts: []string{"n1", AllNodes}}},
			Accessories: []Accessory{{Name: "db", Hosts: []string{"n1"}}, {Name: "cf", Hosts: []string{AllNodes}}},
		}
	}
	node := load()
	node.ResolveAllNodes("n1", true)
	if !slices.Equal(node.Roles[0].Hosts, []string{"n1"}) || !slices.Equal(node.Roles[1].Hosts, []string{"n1"}) ||
		!slices.Equal(node.Accessories[1].Hosts, []string{"n1"}) {
		t.Errorf("node: %+v", node)
	}
	other := load()
	other.ResolveAllNodes("n1", false)
	if len(other.Roles[0].Hosts) != 0 || !slices.Equal(other.Roles[1].Hosts, []string{"n1"}) ||
		len(other.Accessories[1].Hosts) != 0 || !slices.Equal(other.Accessories[0].Hosts, []string{"n1"}) {
		t.Errorf("not a node: %+v", other)
	}
}
