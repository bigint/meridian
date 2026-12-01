package tunnels

import (
	"github.com/bigint/meridian/server/internal/words"
	"slices"
	"sort"
	"strings"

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
// host names count.
func (w *World) NewSetup(project db.Project, hosts []string) *Setup {
	s := &Setup{Project: project, Tunnel: w.For(project.ID), world: w}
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

func (s *Setup) SecretsLine() string { return s.SecretName() + "=$" + s.SecretName() }

func (s *Setup) ConfigPath() string {
	if s.Tunnel != nil {
		if c := s.Tunnel.Configs(); len(c) > 0 {
			return c[0].ConfigPath
		}
	}
	return ConfigPathFor(s.Project, SetupService)
}

func (s *Setup) BootCommand() string { return "kamal accessory boot all -c " + s.ConfigPath() }

func (s *Setup) TokenSaved() bool {
	sec := s.world.SecretNamed(s.Project.ID, s.SecretName())
	return sec != nil && sec.LastSetAt.Valid
}

func (s *Setup) InConfig() bool { return s.Tunnel != nil }
func (s *Setup) Running() bool  { return s.Tunnel != nil && s.Tunnel.State() == "running" }

// EdgeConfig is the accessories-only config that runs a connector on each host.
func (s *Setup) EdgeConfig() string {
	var hosts, accessories []string
	short := map[string]string{}
	counts := map[string]int{}
	for _, h := range s.Hosts {
		short[h] = LabelFor(h)
		counts[short[h]]++
	}
	for _, h := range s.Hosts {
		hosts = append(hosts, "      - "+h+"\n")
		// Servers whose short names clash go by their whole name.
		label := short[h]
		if counts[label] > 1 {
			label = strings.NewReplacer(".", "-", ":", "-").Replace(h)
		}
		accessories = append(accessories, "  cloudflared-"+label+":\n    <<: *cloudflared\n    host: "+h+"\n    options:\n      hostname: "+label+"\n")
	}
	return templates.Render("kamal/edge.yml", map[string]string{
		"tunnel": s.Name(), "secret": s.SecretName(), "config_path": s.ConfigPath(), "service": SetupService,
		"hosts": strings.Join(hosts, ""), "accessories": strings.Join(accessories, "\n"),
	})
}

// ConfigPathFor is where a new config for service goes: the project's first
// glob with one *, else config/deploy*.yml, with the service in the *.
func ConfigPathFor(p db.Project, service string) string {
	glob := "config/deploy*.yml"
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
