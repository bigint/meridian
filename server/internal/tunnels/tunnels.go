// Package tunnels reads Cloudflare Tunnels out of what Meridian knows: every
// cloudflared accessory in a project that reads the same token is one
// tunnel. Git says where the connectors should run and which apps run beside
// them; the agents say whether the connectors run. Meridian never asks
// Cloudflare.
//
// The tunnel routes each app's hostname to http://torii:80, Torii on whichever
// connector's server Cloudflare picks, so an app is safe to serve through it
// only if it runs on every connector's server.
package tunnels

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	Image = "cloudflare/cloudflared"
	// ConnectorImage is the image a connector Meridian writes runs.
	ConnectorImage = Image + ":2026.11.2"
	Secret         = "CLOUDFLARE_TUNNEL_TOKEN"
	// NodesMode is the deploy mode in which Kaji node agents deploy, every
	// node running every app.
	NodesMode       = "nodes"
	nodeRole        = "node"
	accessoriesKind = "accessories"
	// maxName is the longest accessory name Kaji takes.
	maxName = 40
)

// States, least to most worrying.
var States = []string{"running", "unknown", "stopped", "missing"}

var (
	ipFormat   = regexp.MustCompile(`\A[\d.:]+\z`)
	notInNames = regexp.MustCompile(`[^a-z0-9-]+`)
)

// Nodes reports whether the project's apps run on every node, each node
// starting its own connector.
func Nodes(p db.Project) bool { return p.DeployMode == NodesMode }

// Connector is one cloudflared accessory on one host. In a nodes project, a
// connector whose accessory lists every node ("*") is one per node-role
// server, AllNodes set.
type Connector struct {
	Host      string
	Server    *db.Server
	State     string
	Accessory store.Accessory
	Config    db.App
	AllNodes  bool
}

// BootCommand starts it, as a person would type it.
func (c Connector) BootCommand() string { return AccessoryCommand(c.Config, "up", c.Accessory.Name) }

// AccessoryCommand is a `kaji accessory up|down` command for a config.
func AccessoryCommand(config db.App, verb, name string) string {
	parts := []string{"kaji accessory", verb, name, "-c", config.ConfigPath}
	if config.Destination != "" {
		parts = append(parts, "-d "+config.Destination)
	}
	return strings.Join(parts, " ")
}

// Coverage is an app with a hostname and the connector hosts it doesn't run on.
type Coverage struct {
	App     db.App
	Missing []string
	Total   int
	// nodes: the app's project is in nodes mode, where no connector host
	// (no node yet) serves nothing rather than everything.
	nodes bool
}

func (c Coverage) Full() bool    { return len(c.Missing) == 0 && (c.Total > 0 || !c.nodes) }
func (c Coverage) None() bool    { return len(c.Missing) == c.Total }
func (c Coverage) Partial() bool { return !c.Full() && !c.None() }

// Tunnel is every connector reading one token in one project.
type Tunnel struct {
	Project    db.Project
	SecretName string
	Connectors []Connector
	Secret     *db.SecretName
	Coverage   []Coverage
}

// Configs are the configs its connectors live in, in order.
func (t *Tunnel) Configs() []db.App {
	var out []db.App
	for _, c := range t.Connectors {
		if !slices.ContainsFunc(out, func(a db.App) bool { return a.ID == c.Config.ID }) {
			out = append(out, c.Config)
		}
	}
	return out
}

// Name is the config its connectors live in, else its secret.
func (t *Tunnel) Name() string {
	if c := t.Configs(); len(c) == 1 {
		return c[0].Service
	}
	return t.SecretName
}

// ConnectorHosts are its connectors' hosts, once each.
func (t *Tunnel) ConnectorHosts() []string {
	var out []string
	for _, c := range t.Connectors {
		if !slices.Contains(out, c.Host) {
			out = append(out, c.Host)
		}
	}
	return out
}

// NewConfig is the change to one connector on every node, for a nodes
// project whose connectors still run on named servers; nil otherwise. It
// changes the connector config as stored at the last sync.
func (t *Tunnel) NewConfig() *ConnectorChange {
	if !Nodes(t.Project) || len(t.Connectors) == 0 || !slices.ContainsFunc(t.Connectors, func(c Connector) bool { return !c.AllNodes }) {
		return nil
	}
	c := NewConnectorChange(t, []string{appconfig.AllNodes})
	if configs := t.Configs(); len(configs) == 1 {
		c.Source = configs[0].ConfigFiles[configs[0].ConfigPath]
	}
	return c
}

// TokenSet: the token was set through Meridian.
func (t *Tunnel) TokenSet() bool { return t.Secret != nil && t.Secret.LastSetAt.Valid }

// Anchor is the id of its heading on the Tunnels page.
func (t *Tunnel) Anchor() string {
	return fmt.Sprintf("tunnel-%d-%s", t.Project.ID, words.Parameterize(t.SecretName))
}

// State is the worst of its connectors', unknown with none.
func (t *Tunnel) State() string {
	worst := -1
	for _, c := range t.Connectors {
		worst = max(worst, slices.Index(States, c.State))
	}
	if worst < 0 {
		return "unknown"
	}
	return States[worst]
}

// Problems: a connector isn't running. An app missing from a connector's
// server is advice, since Meridian can't see Cloudflare's routes.
func (t *Tunnel) Problems() bool { return t.State() != "running" }

// RunningCount is how many connectors run.
func (t *Tunnel) RunningCount() int {
	n := 0
	for _, c := range t.Connectors {
		if c.State == "running" {
			n++
		}
	}
	return n
}

// Cloudflared: the accessory runs cloudflared.
func Cloudflared(a store.Accessory) bool { return strings.HasPrefix(a.Image, Image) }

// TokenSecret is the repository secret a connector reads its token from.
func TokenSecret(a store.Accessory) string {
	for _, s := range a.Secrets {
		if strings.HasSuffix(s, "TUNNEL_TOKEN") {
			return s
		}
	}
	return ""
}

// LabelFor is the name a connector on host goes by: its first DNS label, or
// the whole IP with dashes, in lowercase.
func LabelFor(host string) string {
	if ipFormat.MatchString(host) {
		return dashed(host)
	}
	return strings.ToLower(strings.SplitN(host, ".", 2)[0])
}

// dashed is host in lowercase with its dots and colons as dashes.
func dashed(host string) string {
	return strings.ToLower(strings.NewReplacer(".", "-", ":", "-").Replace(host))
}

// connectorName is cloudflared-<label> as Kaji takes an accessory's name:
// lowercase letters, digits and dashes, at most 40 characters. A name in
// taken gets -2, -3, … instead.
func connectorName(label string, taken []string) string {
	label = strings.Trim(notInNames.ReplaceAllString(strings.ToLower(label), "-"), "-")
	base := cut("cloudflared-"+label, maxName)
	if !slices.Contains(taken, base) {
		return base
	}
	for n := 2; ; n++ {
		suffix := fmt.Sprintf("-%d", n)
		if name := cut(base, maxName-len(suffix)) + suffix; !slices.Contains(taken, name) {
			return name
		}
	}
}

// cut is s in at most n bytes (names are ASCII), without a dash at the end.
func cut(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.TrimRight(s, "-")
}

// connectorBlock is one connector's entry under accessories:, as the edge
// template documents it.
func connectorBlock(name, host, image, secret string) string {
	if host == appconfig.AllNodes {
		host = `"` + host + `"` // a bare * is a YAML alias
	}
	return "  " + name + ":\n" +
		"    image: " + image + "\n" +
		"    hosts: [" + host + "]\n" +
		"    cmd: [tunnel, --no-autoupdate, run]\n" +
		"    env: {secret: [TUNNEL_TOKEN:" + secret + "]}\n"
}

// World is what tunnels are read from, loaded once.
type World struct {
	Projects   map[int64]db.Project
	Apps       []db.App // ordered by service, destination
	Servers    []db.Server
	appServers map[int64][]*db.Server
	secrets    map[string]db.SecretName // project id + name
	placements map[string]string        // server id + service: state, running first
	now        time.Time
}

// Load reads the world in a handful of queries.
func Load(ctx context.Context, q *db.Queries, now time.Time) (*World, error) {
	w := &World{Projects: map[int64]db.Project{}, appServers: map[int64][]*db.Server{}, secrets: map[string]db.SecretName{}, placements: map[string]string{}, now: now}
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		w.Projects[p.ID] = p
	}
	if w.Apps, err = q.ListAppsOrdered(ctx); err != nil {
		return nil, err
	}
	if w.Servers, err = q.ListServersOrdered(ctx); err != nil {
		return nil, err
	}
	byID := map[int64]*db.Server{}
	for i := range w.Servers {
		byID[w.Servers[i].ID] = &w.Servers[i]
	}
	assignments, err := q.ListAllAssignments(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range assignments {
		if s := byID[a.ServerID]; s != nil && !slices.Contains(w.appServers[a.AppID], s) {
			w.appServers[a.AppID] = append(w.appServers[a.AppID], s)
		}
	}
	secrets, err := q.ListAllSecretNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range secrets {
		w.secrets[fmt.Sprint(s.ProjectID, " ", s.Name)] = s
	}
	var services []sql.NullString
	for _, a := range w.Apps {
		for _, acc := range a.Accessories {
			if Cloudflared(acc) {
				services = append(services, sql.NullString{String: acc.Service, Valid: true})
			}
		}
	}
	if len(services) > 0 {
		rows, err := q.ListAccessoryPlacements(ctx, services)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			k := fmt.Sprint(r.ServerID, " ", r.Service.String)
			if _, ok := w.placements[k]; !ok {
				w.placements[k] = r.State.String
			}
		}
	}
	return w, nil
}

// ServerFor finds a host's server as sync.ServerForHost does, without
// creating one: by hostname, else by name.
func (w *World) ServerFor(host string) *db.Server {
	for i := range w.Servers {
		if w.Servers[i].Hostname == host {
			return &w.Servers[i]
		}
	}
	for i := range w.Servers {
		if w.Servers[i].Name == host {
			return &w.Servers[i]
		}
	}
	return nil
}

// AppServers are the servers Git places an app on.
func (w *World) AppServers(appID int64) []*db.Server { return w.appServers[appID] }

// SecretNamed is a project's secret name, or nil.
func (w *World) SecretNamed(projectID int64, name string) *db.SecretName {
	if s, ok := w.secrets[fmt.Sprint(projectID, " ", name)]; ok {
		return &s
	}
	return nil
}

func (w *World) state(server *db.Server, service string) string {
	if server == nil || !server.LastSeenAt.Valid || ingest.Stale(*server, w.now) {
		return "unknown"
	}
	st, ok := w.placements[fmt.Sprint(server.ID, " ", service)]
	switch {
	case !ok:
		return "missing"
	case st == "running":
		return "running"
	}
	return "stopped"
}

// Deployable are a project's apps that aren't accessories-only configs.
func (w *World) Deployable(projectID int64) []db.App {
	var out []db.App
	for _, a := range w.Apps {
		if a.ProjectID == projectID && a.Kind != accessoriesKind {
			out = append(out, a)
		}
	}
	return out
}

// Coverage is every app with a hostname, and the hosts it doesn't run on.
// Only roles behind Torii count. In a nodes project see nodesCoverage.
func (w *World) Coverage(apps []db.App, hosts []string) []Coverage {
	var out []Coverage
	for _, app := range apps {
		if len(app.Hostnames) == 0 {
			continue
		}
		if Nodes(w.Projects[app.ProjectID]) {
			out = append(out, w.nodesCoverage(app, hosts))
			continue
		}
		var proxied []string
		for _, r := range app.Roles {
			if r.Proxy {
				proxied = append(proxied, r.Hosts...)
			}
		}
		var on []int64
		for _, s := range w.AppServers(app.ID) {
			if slices.Contains(proxied, s.Hostname) || slices.Contains(proxied, s.Name) {
				on = append(on, s.ID)
			}
		}
		c := Coverage{App: app, Total: len(hosts), Missing: []string{}}
		for _, h := range hosts {
			if s := w.ServerFor(h); s == nil || !slices.Contains(on, s.ID) {
				c.Missing = append(c.Missing, h)
			}
		}
		out = append(out, c)
	}
	return out
}

// nodesCoverage is Coverage in a nodes project, where hosts may hold
// appconfig.AllNodes, every server with role node. Git says where an app
// runs, as each node reads it: a host serves the app only when every role
// behind Torii runs there, by "*" on a node or by the host's own name.
func (w *World) nodesCoverage(app db.App, hosts []string) Coverage {
	var expanded []string
	for _, h := range hosts {
		if h != appconfig.AllNodes {
			if !slices.Contains(expanded, h) {
				expanded = append(expanded, h)
			}
			continue
		}
		for _, s := range w.Servers {
			if s.Role == nodeRole && !slices.Contains(expanded, s.Name) {
				expanded = append(expanded, s.Name)
			}
		}
	}
	var proxied []store.Role
	for _, r := range app.Roles {
		if r.Proxy {
			proxied = append(proxied, r)
		}
	}
	c := Coverage{App: app, Total: len(expanded), Missing: []string{}, nodes: true}
	for _, h := range expanded {
		s := w.ServerFor(h)
		runs := len(proxied) > 0
		for _, r := range proxied {
			byStar := s != nil && s.Role == nodeRole && slices.Contains(r.Hosts, appconfig.AllNodes)
			byName := slices.Contains(r.Hosts, h) || s != nil && (slices.Contains(r.Hosts, s.Name) || slices.Contains(r.Hosts, s.Hostname))
			if !byStar && !byName {
				runs = false
				break
			}
		}
		if !runs {
			c.Missing = append(c.Missing, h)
		}
	}
	return c
}

// All are the tunnels, of one project when projectID isn't 0, problems first.
func (w *World) All(projectID int64) []*Tunnel {
	type key struct {
		project int64
		secret  string
	}
	groups := map[key][]Connector{}
	var order []key
	for _, app := range w.Apps {
		if projectID != 0 && app.ProjectID != projectID {
			continue
		}
		for _, acc := range app.Accessories {
			if !Cloudflared(acc) {
				continue
			}
			secret := TokenSecret(acc)
			if secret == "" {
				secret = app.Service + "/" + acc.Name
			}
			k := key{app.ProjectID, secret}
			if _, ok := groups[k]; !ok {
				order = append(order, k)
			}
			nodes := Nodes(w.Projects[app.ProjectID])
			for _, host := range acc.Hosts {
				if nodes && host == appconfig.AllNodes {
					for i := range w.Servers {
						if server := &w.Servers[i]; server.Role == nodeRole {
							groups[k] = append(groups[k], Connector{Host: server.Name, Server: server, State: w.state(server, acc.Service), Accessory: acc, Config: app, AllNodes: true})
						}
					}
					continue
				}
				server := w.ServerFor(host)
				groups[k] = append(groups[k], Connector{Host: host, Server: server, State: w.state(server, acc.Service), Accessory: acc, Config: app})
			}
		}
	}
	var out []*Tunnel
	for _, k := range order {
		t := &Tunnel{Project: w.Projects[k.project], SecretName: k.secret, Connectors: groups[k], Secret: w.SecretNamed(k.project, k.secret)}
		t.Coverage = w.Coverage(w.Deployable(k.project), t.ConnectorHosts())
		out = append(out, t)
	}
	idx := map[*Tunnel]int{}
	for i, t := range out {
		idx[t] = i
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Problems() != b.Problems() {
			return a.Problems()
		}
		if sa, sb := slices.Index(States, a.State()), slices.Index(States, b.State()); sa != sb {
			return sa > sb
		}
		return idx[a] < idx[b]
	})
	return out
}

// For is the project's tunnel, if it has one.
func (w *World) For(projectID int64) *Tunnel {
	if all := w.All(projectID); len(all) > 0 {
		return all[0]
	}
	return nil
}

// ForConfig is the tunnel whose connectors this config runs, if any.
func (w *World) ForConfig(config db.App) *Tunnel {
	for _, t := range w.All(config.ProjectID) {
		if slices.ContainsFunc(t.Configs(), func(a db.App) bool { return a.ID == config.ID }) {
			return t
		}
	}
	return nil
}
