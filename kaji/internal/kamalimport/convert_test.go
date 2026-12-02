package kamalimport

import (
	"os"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
)

func load(t *testing.T, out []byte) *appconfig.Config {
	t.Helper()
	cfg, err := appconfig.Load(map[string]string{"c.yml": string(out)}, "c.yml", "")
	if err != nil {
		t.Fatalf("output does not load: %v\n%s", err, out)
	}
	return cfg
}

func hasWarning(ws []string, parts ...string) bool {
next:
	for _, w := range ws {
		for _, p := range parts {
			if !strings.Contains(w, p) {
				continue next
			}
		}
		return true
	}
	return false
}

func TestImportMeridianOwnConfig(t *testing.T) {
	src, err := os.ReadFile("testdata/meridian-deploy.yml")
	if err != nil {
		t.Fatal(err)
	}
	out, warnings, err := Convert(src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)
	if cfg.App != "meridian" {
		t.Errorf("app = %q", cfg.App)
	}
	if len(cfg.Roles) != 1 || cfg.Roles[0].Name != "web" {
		t.Fatalf("roles = %+v", cfg.Roles)
	}
	h := cfg.Roles[0].HTTP
	if h == nil || len(h.Hosts) != 1 || h.Hosts[0] != "meridian.example.com" || !h.TLS {
		t.Errorf("http = %+v", h)
	}
	if len(cfg.Volumes) != 1 || cfg.Volumes[0] != "meridian_storage:/meridian/storage" {
		t.Errorf("volumes = %v", cfg.Volumes)
	}
	if cfg.Registry.Password != "KAMAL_REGISTRY_PASSWORD" || cfg.Env.Clear["MERIDIAN_URL"] != "https://meridian.example.com" {
		t.Errorf("registry/env = %+v %+v", cfg.Registry, cfg.Env)
	}
	if !hasWarning(warnings, "builder") || !hasWarning(warnings, "aliases") {
		t.Errorf("warnings = %q", warnings)
	}
	if !hasWarning(warnings, "builder.args.VERSION", "ERB") {
		t.Errorf("no ERB warning naming the key: %q", warnings)
	}
}

func TestImportERBWarns(t *testing.T) {
	src := "service: shop\nimage: ghcr.io/acme/shop\nservers:\n  - 1.2.3.4\nenv:\n  clear:\n    A: \"<%= ENV['A'] %>\"\n    B: ok\n"
	out, warnings, err := Convert([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(warnings, "env.clear.A", "ERB") {
		t.Errorf("warnings = %q", warnings)
	}
	cfg := load(t, out)
	if _, ok := cfg.Env.Clear["A"]; ok || cfg.Env.Clear["B"] != "ok" {
		t.Errorf("env = %v", cfg.Env.Clear)
	}
}

func TestImportERBInStructure(t *testing.T) {
	_, _, err := Convert([]byte("service: shop\n<% if x %>\nimage: a\n<% end %>\n"))
	if err == nil || !strings.Contains(err.Error(), "ERB") {
		t.Fatalf("err = %v", err)
	}
}

func TestImportAppTemplate(t *testing.T) {
	src, err := os.ReadFile("testdata/app-template.yml")
	if err != nil {
		t.Fatal(err)
	}
	out, warnings, err := Convert(src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)
	web := cfg.Roles[0]
	if web.Port != 3000 || web.HTTP.HealthPath != "/up" || len(web.HTTP.LogRequestHeaders) != 2 {
		t.Errorf("web = %+v http=%+v", web, web.HTTP)
	}
	jobs := cfg.Roles[1]
	if jobs.HTTP != nil || len(jobs.Cmd) != 1 || jobs.Cmd[0] != "bin/jobs" {
		t.Errorf("jobs = %+v", jobs)
	}
	if cfg.Labels["meridian.kind"] != "rails" || len(cfg.Env.Secret) != 1 {
		t.Errorf("labels/env = %v %+v", cfg.Labels, cfg.Env)
	}
	if !hasWarning(warnings, "builder") {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestImportAccessoriesAndRoles(t *testing.T) {
	src := `service: shop
image: ghcr.io/acme/shop
servers:
  web: [1.1.1.1]
  workers:
    hosts: [2.2.2.2]
    cmd: bin/jobs --fast
proxy:
  hosts: [a.example.com, b.example.com]
  ssl: true
  app_port: 3000
  healthcheck:
    path: /healthz
ssh:
  user: deploy
  port: 2222
accessories:
  db:
    image: postgres:17
    host: 3.3.3.3
    port: "127.0.0.1:5432:5432"
    env:
      secret: [POSTGRES_PASSWORD]
    volumes: ["db:/var/lib/postgresql/data"]
    files: [a:b]
hooks: {}
`
	out, warnings, err := Convert([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)
	if cfg.SSH.User != "deploy" || cfg.SSH.Port != 2222 {
		t.Errorf("ssh = %+v", cfg.SSH)
	}
	web := cfg.Roles[0]
	if len(web.HTTP.Hosts) != 2 || web.HTTP.HealthPath != "/healthz" || cfg.Roles[1].HTTP != nil {
		t.Errorf("roles = %+v", cfg.Roles)
	}
	if len(cfg.Roles[1].Cmd) != 2 {
		t.Errorf("cmd = %v", cfg.Roles[1].Cmd)
	}
	db := cfg.Accessories[0]
	if db.Hosts[0] != "3.3.3.3" || db.Ports[0] != "127.0.0.1:5432:5432" || db.Env.Secret[0] != "POSTGRES_PASSWORD" {
		t.Errorf("db = %+v", db)
	}
	if !hasWarning(warnings, "hooks") || !hasWarning(warnings, "accessories.db.files") {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestImportKeyOrder(t *testing.T) {
	src := "volumes: [a:/b]\nregistry: {server: ghcr.io, username: u, password: [P]}\nimage: ghcr.io/a/b\nservers: [1.1.1.1]\nservice: x\n"
	out, _, err := Convert([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var idx []int
	for _, k := range []string{"app:", "image:", "servers:", "registry:", "volumes:"} {
		idx = append(idx, strings.Index(string(out), "\n"+k)+1)
		if k == "app:" {
			idx[0] = strings.Index(string(out), k)
		}
	}
	for i := 1; i < len(idx); i++ {
		if idx[i] <= idx[i-1] {
			t.Fatalf("order wrong:\n%s", out)
		}
	}
}

func TestImportProxyWithoutHost(t *testing.T) {
	for name, proxy := range map[string]string{
		"no host":  "proxy:\n  app_port: 3000\n  ssl: true\n",
		"erb host": "proxy:\n  host: <%= ENV[\"HOST\"] %>\n  app_port: 3000\n",
	} {
		t.Run(name, func(t *testing.T) {
			src := "service: shop\nimage: ghcr.io/acme/shop\nservers: [1.1.1.1]\n" + proxy
			out, warnings, err := Convert([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			cfg := load(t, out) // http without hosts would not load
			if cfg.Roles[0].HTTP != nil || cfg.Roles[0].Port != 3000 {
				t.Errorf("role = %+v", cfg.Roles[0])
			}
			if !hasWarning(warnings, "proxy has no host") {
				t.Errorf("warnings = %q", warnings)
			}
		})
	}
}

func TestImportDropsOldMeridianAgent(t *testing.T) {
	src, err := os.ReadFile("testdata/old-agent.yml")
	if err != nil {
		t.Fatal(err)
	}
	out, warnings, err := Convert(src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)
	if len(cfg.Accessories) != 1 || cfg.Accessories[0].Name != "db" {
		t.Errorf("accessories = %+v", cfg.Accessories)
	}
	for _, name := range []string{"meridian_docker", "meridian_agent"} {
		want := "accessory " + name + " is Meridian's old agent and was dropped; install the agent with its own config (see Agents)"
		found := false
		for _, w := range warnings {
			if w == want {
				found = true
			}
			if strings.Contains(w, "accessories."+name+".") {
				t.Errorf("warning about a dropped accessory's keys: %q", w)
			}
		}
		if !found {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}

// A real config with tagged hosts, host-tag env, anchors and merge keys,
// files, directories and a deploy timeout.
func TestImportTagsAnchorsAndDirectories(t *testing.T) {
	src, err := os.ReadFile("testdata/umami.yml")
	if err != nil {
		t.Fatal(err)
	}
	out, warnings, err := Convert(src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)

	// Every host survives; only its tag is dropped.
	web := cfg.Roles[0]
	want := []string{"aps2-az1-node-01", "aps2-az1-node-02", "apse1-az1-node-01", "apse2-az1-node-01", "euc1-az1-node-01", "use1-az1-node-01"}
	if strings.Join(web.Hosts, ",") != strings.Join(want, ",") {
		t.Errorf("hosts = %v", web.Hosts)
	}
	if !hasWarning(warnings, "servers.web.hosts[0]", "tag primary") {
		t.Errorf("no warning for the dropped tag: %q", warnings)
	}
	// env.tags is not a variable.
	if _, ok := cfg.Env.Clear["tags"]; ok {
		t.Errorf("env.tags became a variable: %v", cfg.Env.Clear)
	}
	if !hasWarning(warnings, "env.tags", "role") {
		t.Errorf("no warning for env.tags: %q", warnings)
	}
	// deploy_timeout becomes the health timeout.
	if web.HTTP == nil || web.HTTP.HealthTimeout.Seconds() != 180 {
		t.Errorf("http = %+v", web.HTTP)
	}

	// Merge keys are resolved: every replica has the anchor's image, cmd and env.
	byName := map[string]appconfig.Accessory{}
	for _, a := range cfg.Accessories {
		byName[a.Name] = a
	}
	for _, name := range []string{"db-replica", "db-replica-sydney", "db-replica-frankfurt", "db-replica-newyork"} {
		a := byName[name]
		if a.Image != "postgres:17-alpine" || len(a.Cmd) == 0 || a.Env.Clear["PRIMARY_HOST"] != "aps2-az1-node-01" {
			t.Errorf("%s = %+v", name, a)
		}
		if len(a.Ports) != 1 || a.Ports[0] != "5432:5432" {
			t.Errorf("%s ports = %v", name, a.Ports)
		}
		if len(a.Volumes) != 1 || a.Volumes[0] != "umami-"+name+"-data:/var/lib/postgresql/data" {
			t.Errorf("%s volumes = %v", name, a.Volumes)
		}
	}
	if hasWarning(warnings, "<<") || hasWarning(warnings, "x-replica") {
		t.Errorf("merge keys warned instead of resolved: %q", warnings)
	}
	// directories become named volumes, with a warning; files can't be carried.
	if v := byName["db"].Volumes; len(v) != 1 || v[0] != "umami-db-data:/var/lib/postgresql/data" {
		t.Errorf("db volumes = %v", v)
	}
	if !hasWarning(warnings, "accessories.db.directories", "volume") {
		t.Errorf("no warning for directories: %q", warnings)
	}
	if !hasWarning(warnings, "accessories.db.files") {
		t.Errorf("no warning for files: %q", warnings)
	}
}

func TestImportEdgeAnchors(t *testing.T) {
	src, err := os.ReadFile("testdata/edge.yml")
	if err != nil {
		t.Fatal(err)
	}
	out, warnings, err := Convert(src)
	if err != nil {
		t.Fatal(err)
	}
	cfg := load(t, out)
	if len(cfg.Accessories) != 3 {
		t.Fatalf("accessories = %+v", cfg.Accessories)
	}
	for _, a := range cfg.Accessories {
		if a.Image != "cloudflare/cloudflared:2026.11.2" || len(a.Env.Secret) != 1 || a.Env.Secret[0] != "TUNNEL_TOKEN:CLOUDFLARE_TUNNEL_TOKEN" {
			t.Errorf("%s = %+v", a.Name, a)
		}
	}
	if !hasWarning(warnings, "options") {
		t.Errorf("no warning for options: %q", warnings)
	}
}

// Kamal pulls registry.server/image; Kaji pulls the image as written.
func TestImportPrefixesTheRegistry(t *testing.T) {
	for _, tc := range []struct{ image, server, want string }{
		{"bigint/yoginth-com", "registry:5000", "registry:5000/bigint/yoginth-com"},
		{"acme/shop", "ghcr.io", "ghcr.io/acme/shop"},
		{"ghcr.io/acme/shop", "ghcr.io", "ghcr.io/acme/shop"},
		{"acme/shop", "", "acme/shop"},
		{"acme/shop", "docker.io", "acme/shop"},
	} {
		src := "service: shop\nimage: " + tc.image + "\nservers: [web-1]\n"
		if tc.server != "" {
			src += "registry:\n  server: " + tc.server + "\n  username: u\n  password: [P]\n"
		}
		out, _, err := Convert([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if cfg := load(t, out); cfg.Image != tc.want {
			t.Errorf("%s on %q: image = %q, want %q", tc.image, tc.server, cfg.Image, tc.want)
		}
	}
}
