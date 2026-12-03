package tunnels

import (
	"github.com/bigint/meridian/server/internal/words"
	"slices"
	"sort"
	"strings"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/templates"
)

// SetupService is the edge config's service.
const SetupService = "edge"

// Setup is what it takes to serve a project's apps through one tunnel, in
// the project's own names: which servers run a connector, the edge config
// that starts them, and which apps the tunnel can serve from those servers.
type Setup struct {
	Project  db.Project
	Tunnel   *Tunnel
	Hosts    []string
	Coverage []Coverage
	world    *World
}

// NewSetup picks the hosts asked for, else the tunnel's, else every
// candidate. Picks come from the URL and go into a config to commit, so only
// host names count. A nodes project's connector runs on every node, so it
// picks nothing.
func (w *World) NewSetup(project db.Project, hosts []string) *Setup {
	s := &Setup{Project: project, Tunnel: w.For(project.ID), world: w}
	if Nodes(project) {
		s.Hosts = []string{appconfig.AllNodes}
		s.Coverage = w.Coverage(w.Deployable(project.ID), s.Hosts)
		return s
	}
	if len(hosts) == 0 && s.Tunnel != nil {
		hosts = s.Tunnel.ConnectorHosts()
	}
	if len(hosts) == 0 {
		for _, srv := range s.Candidates() {
			hosts = append(hosts, srv.Hostname)
		}
	}
	for _, h := range hosts {
		if ingest.HostFormat.MatchString(h) && !slices.Contains(s.Hosts, h) {
			s.Hosts = append(s.Hosts, h)
		}
	}
	s.Coverage = w.Coverage(w.Deployable(project.ID), s.Hosts)
	return s
}

// Candidates are every server one of the project's apps runs on, by name.
func (s *Setup) Candidates() []db.Server {
	var out []db.Server
	for _, a := range s.world.Deployable(s.Project.ID) {
		for _, srv := range s.world.AppServers(a.ID) {
			if !slices.ContainsFunc(out, func(o db.Server) bool { return o.ID == srv.ID }) {
				out = append(out, *srv)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Setup) Name() string {
	if s.Tunnel != nil {
		return s.Tunnel.Name()
	}
	return words.Parameterize(s.Project.Name)
}

func (s *Setup) SecretName() string {
	if s.Tunnel != nil {
		return s.Tunnel.SecretName
	}
	return Secret
}

// config is the tunnel's config, else the one the edge config would be.
func (s *Setup) config() db.App {
	if s.Tunnel != nil {
		if c := s.Tunnel.Configs(); len(c) > 0 {
			return c[0]
		}
	}
	return db.App{ConfigPath: ConfigPathFor(s.Project, SetupService)}
}

func (s *Setup) ConfigPath() string { return s.config().ConfigPath }

// BootCommands start each connector: those the tunnel's config names once
// it exists, else one per host of the edge config to add. A nodes project
// has none: each node starts its connector once its apps are running.
func (s *Setup) BootCommands() []string {
	if Nodes(s.Project) {
		return nil
	}
	var out []string
	if s.Tunnel != nil {
		for _, c := range s.Tunnel.Connectors {
			if cmd := c.BootCommand(); !slices.Contains(out, cmd) {
				out = append(out, cmd)
			}
		}
		return out
	}
	for _, c := range s.connectors() {
		out = append(out, AccessoryCommand(s.config(), "up", c.name))
	}
	return out
}

func (s *Setup) TokenSaved() bool {
	sec := s.world.SecretNamed(s.Project.ID, s.SecretName())
	return sec != nil && sec.LastSetAt.Valid
}

func (s *Setup) InConfig() bool { return s.Tunnel != nil }
func (s *Setup) Running() bool  { return s.Tunnel != nil && s.Tunnel.State() == "running" }

type named struct{ host, name string }

// connectors are the hosts with their connectors' names: cloudflared-<short
// name>, or, for servers whose short names clash, their whole names.
func (s *Setup) connectors() []named {
	short := map[string]string{}
	counts := map[string]int{}
	for _, h := range s.Hosts {
		short[h] = LabelFor(h)
		counts[short[h]]++
	}
	var out []named
	var taken []string
	for _, h := range s.Hosts {
		label := short[h]
		if counts[label] > 1 {
			label = dashed(h)
		}
		name := connectorName(label, taken)
		taken = append(taken, name)
		out = append(out, named{h, name})
	}
	return out
}

// EdgeConfig is the accessories-only config that runs a connector on each
// host, or, in a nodes project, one connector on every node.
func (s *Setup) EdgeConfig() string {
	name, accessories := "kaji/edge.yml", ""
	if Nodes(s.Project) {
		name, accessories = "kaji/edge-nodes.yml", connectorBlock(nodesConnector, appconfig.AllNodes, ConnectorImage, s.SecretName())
	} else {
		for _, c := range s.connectors() {
			accessories += connectorBlock(c.name, c.host, ConnectorImage, s.SecretName())
		}
	}
	return templates.Render(name, map[string]string{
		"app": SetupService, "tunnel": s.Name(), "secret": s.SecretName(), "accessories": accessories,
	})
}

// nodesConnector is a nodes project's one connector.
const nodesConnector = "cloudflared"

// ConfigPathFor is where a new config for service goes: the project's first
// glob with one *, else config/*.yml, with the service in the *.
func ConfigPathFor(p db.Project, service string) string {
	glob := "config/*.yml"
	for _, g := range p.ConfigGlobs {
		g = strings.ReplaceAll(g, "**/", "")
		if strings.Count(g, "*") == 1 {
			glob = g
			break
		}
	}
	prefix, suffix, _ := strings.Cut(glob, "*")
	sep := "-"
	if prefix == "" || strings.HasSuffix(prefix, "/") || strings.HasSuffix(prefix, ".") || strings.HasSuffix(prefix, "-") || strings.HasSuffix(prefix, "_") {
		sep = ""
	}
	return prefix + sep + service + suffix
}
