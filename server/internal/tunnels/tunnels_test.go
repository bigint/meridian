package tunnels

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

func TestAccessoryCommand(t *testing.T) {
	edge := db.App{ConfigPath: "config/edge.yml"}
	if got, want := AccessoryCommand(edge, "up", "cloudflared-web-1"), "kaji accessory up cloudflared-web-1 -c config/edge.yml"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	shop := db.App{ConfigPath: "config/shop.yml", Destination: "production"}
	if got, want := AccessoryCommand(shop, "down", "cloudflared-web-2"), "kaji accessory down cloudflared-web-2 -c config/shop.yml -d production"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	c := Connector{Accessory: store.Accessory{Name: "cloudflared-web-1"}, Config: edge}
	if got, want := c.BootCommand(), "kaji accessory up cloudflared-web-1 -c config/edge.yml"; got != want {
		t.Errorf("connector: got %q, want %q", got, want)
	}
}

func TestConfigPathFor(t *testing.T) {
	for _, tc := range []struct {
		globs []string
		want  string
	}{
		{nil, "config/shop.yml"},
		{[]string{"deploy/*.yml"}, "deploy/shop.yml"},
		{[]string{"apps/**/*.yml"}, "apps/shop.yml"},
		{[]string{"config/deploy*.yml"}, "config/deploy-shop.yml"},
	} {
		if got := ConfigPathFor(db.Project{ConfigGlobs: tc.globs}, "shop"); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.globs, got, tc.want)
		}
	}
}

var project = db.Project{ID: 1, Name: "Infra", RepoFullName: "example/infra", DefaultBranch: "main"}

// load is the config's accessories by name, as appconfig reads them.
func load(t *testing.T, path, text string) map[string]appconfig.Accessory {
	t.Helper()
	cfg, err := appconfig.Load(map[string]string{path: text}, path, "")
	if err != nil {
		t.Fatalf("%s doesn't load: %v\n%s", path, err, text)
	}
	out := map[string]appconfig.Accessory{}
	for _, a := range cfg.Accessories {
		out[a.Name] = a
	}
	return out
}

func TestSetupEdgeConfigLoads(t *testing.T) {
	long := "an-uncommonly-long-server-name-for-a-tunnel.example.com"
	hosts := []string{"web-1.fra.example.com", "web-1.blr.example.com", "API-2.example.com", "10.0.0.5", long, "worker.example.com", "worker.example.org"}
	s := (&World{}).NewSetup(project, hosts)
	if !slices.Equal(s.Hosts, hosts) {
		t.Fatalf("hosts = %v", s.Hosts)
	}
	text := s.EdgeConfig()
	accessories := load(t, "config/edge.yml", text)
	if len(accessories) != len(hosts) {
		t.Fatalf("%d accessories for %d hosts:\n%s", len(accessories), len(hosts), text)
	}
	commands := s.BootCommands()
	if len(commands) != len(hosts) {
		t.Fatalf("boot commands = %q", commands)
	}
	for i, h := range hosts {
		name := strings.Fields(commands[i])[3]
		if want := "kaji accessory up " + name + " -c config/edge.yml"; commands[i] != want {
			t.Errorf("command %d = %q, want %q", i, commands[i], want)
		}
		a, ok := accessories[name]
		if !ok {
			t.Errorf("%s: no accessory %s in the config", h, name)
			continue
		}
		if !slices.Equal(a.Hosts, []string{h}) || a.Image != ConnectorImage || !slices.Equal(a.Env.Secret, []string{"TUNNEL_TOKEN:" + Secret}) {
			t.Errorf("%s: accessory %+v", h, a)
		}
	}
	for _, want := range []string{"cloudflared-web-1-fra-example-com", "cloudflared-web-1-blr-example-com", "cloudflared-api-2", "cloudflared-10-0-0-5"} {
		if _, ok := accessories[want]; !ok {
			t.Errorf("no accessory %s: %v", want, commands)
		}
	}
}

// fromConfig is the tunnel a sync would read from the edge config text.
func fromConfig(t *testing.T, text string) *Tunnel {
	t.Helper()
	results, err := appconfigs.Parser{}.Parse(context.Background(), map[string]string{"config/edge.yml": text}, []appconfigs.Entry{{Path: "config/edge.yml"}})
	if err != nil || len(results) != 1 || results[0].Error != nil {
		t.Fatalf("parse: %v %+v", err, results)
	}
	config := db.App{ID: 7, ProjectID: project.ID, Service: "edge", ConfigPath: "config/edge.yml", Kind: "accessories", Accessories: results[0].Accessories}
	tun := &Tunnel{Project: project}
	for _, acc := range results[0].Accessories {
		if !Cloudflared(acc) {
			continue
		}
		tun.SecretName = TokenSecret(acc)
		for _, h := range acc.Hosts {
			tun.Connectors = append(tun.Connectors, Connector{Host: h, Accessory: acc, Config: config})
		}
	}
	return tun
}

// A change that adds one host and drops another still loads, and the added
// host, whose first DNS label is already a connector's, gets a name of its own.
func TestConnectorChangeLoads(t *testing.T) {
	source := (&World{}).NewSetup(project, []string{"web-1.fra.example.com", "api-1.example.com"}).EdgeConfig()
	// Something else the file runs, which the change leaves alone.
	source += "\n  # Not a connector.\n  redis:\n    image: redis:8\n    hosts: [api-1.example.com]\n"
	tun := fromConfig(t, source)
	if got := tun.ConnectorHosts(); !slices.Equal(got, []string{"web-1.fra.example.com", "api-1.example.com"}) {
		t.Fatalf("connector hosts = %v", got)
	}

	c := NewConnectorChange(tun, []string{"web-1.fra.example.com", "web-1.blr.example.com"})
	c.Source = source
	if p := c.Problems(); len(p) > 0 {
		t.Fatalf("problems: %v", p)
	}
	content := c.Content()
	accessories := load(t, "config/edge.yml", content)
	want := map[string]string{"cloudflared-web-1": "web-1.fra.example.com", "cloudflared-web-1-2": "web-1.blr.example.com", "redis": "api-1.example.com"}
	if len(accessories) != len(want) {
		t.Fatalf("accessories %v, want %v:\n%s", accessories, want, content)
	}
	for name, host := range want {
		if a, ok := accessories[name]; !ok || !slices.Equal(a.Hosts, []string{host}) {
			t.Errorf("%s: %+v, want it on %s:\n%s", name, a, host, content)
		}
	}
	if a := accessories["cloudflared-web-1-2"]; a.Image != ConnectorImage || !slices.Equal(a.Env.Secret, []string{"TUNNEL_TOKEN:" + Secret}) || !slices.Equal(a.Cmd, []string{"tunnel", "--no-autoupdate", "run"}) {
		t.Errorf("added connector = %+v", a)
	}
	if !strings.Contains(content, "# Not a connector.") || !strings.HasPrefix(content, "# Cloudflare Tunnel") {
		t.Errorf("the change lost lines it didn't touch:\n%s", content)
	}
	if got, want := c.RemoveCommands(), []string{"kaji accessory down cloudflared-api-1 -c config/edge.yml"}; !slices.Equal(got, want) {
		t.Errorf("remove commands = %q, want %q", got, want)
	}
	if got, want := c.BootCommands(), []string{"kaji accessory up cloudflared-web-1-2 -c config/edge.yml"}; !slices.Equal(got, want) {
		t.Errorf("boot commands = %q, want %q", got, want)
	}
	if body := c.Body(nil); strings.Contains(strings.ToLower(body), "kamal") {
		t.Errorf("body names Kamal:\n%s", body)
	}
}

func TestConnectorNameFitsKaji(t *testing.T) {
	taken := []string{}
	for range 3 {
		name := connectorName("An_Uncommonly.Long-Server-Name-For-A-Tunnel", taken)
		if len(name) > 40 || name != strings.ToLower(name) || strings.HasSuffix(name, "-") || slices.Contains(taken, name) {
			t.Fatalf("name %q, taken %v", name, taken)
		}
		taken = append(taken, name)
	}
}

// Once the tunnel exists, setup starts the connectors its config names, not
// names made up from hosts: after a change, web-1.blr's is cloudflared-web-1-2.
func TestSetupBootCommandsNameTheConfigsConnectors(t *testing.T) {
	source := (&World{}).NewSetup(project, []string{"web-1.fra.example.com", "api-1.example.com"}).EdgeConfig()
	c := NewConnectorChange(fromConfig(t, source), []string{"web-1.fra.example.com", "web-1.blr.example.com"})
	c.Source = source
	content := c.Content()
	accessories := load(t, "config/edge.yml", content)

	tun := fromConfig(t, content)
	w := &World{Projects: map[int64]db.Project{project.ID: project}, Apps: []db.App{tun.Connectors[0].Config}}
	commands := w.NewSetup(project, nil).BootCommands()
	want := []string{"kaji accessory up cloudflared-web-1 -c config/edge.yml", "kaji accessory up cloudflared-web-1-2 -c config/edge.yml"}
	if !slices.Equal(commands, want) {
		t.Fatalf("boot commands = %q, want %q", commands, want)
	}
	for _, cmd := range commands {
		if _, ok := accessories[strings.Fields(cmd)[3]]; !ok {
			t.Errorf("%q names no accessory of:\n%s", cmd, content)
		}
	}
}

// In a nodes project every node runs every app, so every app is covered.
func TestCoverageNodesAllCovered(t *testing.T) {
	nodes := db.Project{ID: 2, Name: "Fleet", DeployMode: NodesMode}
	shop := db.App{ID: 1, ProjectID: nodes.ID, Service: "shop", Hostnames: store.Strings{"shop.example.com"}}
	w := &World{Projects: map[int64]db.Project{nodes.ID: nodes}, Apps: []db.App{shop}, Servers: []db.Server{{ID: 1, Name: "node-1", Role: "node"}}}
	coverage := w.Coverage([]db.App{shop}, []string{"node-1", "node-2"})
	if len(coverage) != 1 || !coverage[0].Full() || coverage[0].Partial() || coverage[0].None() {
		t.Fatalf("coverage = %+v", coverage)
	}
	if s := w.NewSetup(nodes, nil); len(s.Coverage) != 1 || !s.Coverage[0].Full() {
		t.Errorf("setup coverage = %+v", s.Coverage)
	}
}
