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
