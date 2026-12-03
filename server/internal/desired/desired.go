// Package desired builds what one server in nodes mode should run: a Unit
// for every app Git places on it in a nodes project, and the keys of units
// it reported that Git no longer has.
package desired

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// Problem is why one app on the server is left out of its desired state.
// Exactly one of MissingSecrets, ConfigError, NoMatchingHost,
// ConflictsWith and KeyTooLong is set. It
// never holds a secret's value.
type Problem struct {
	AppID   int64  `json:"app_id"`
	Project int64  `json:"project"`
	Key     string `json:"key"`
	// MissingSecrets are names what runs on this server reads that Meridian
	// has no value for, or cannot open (no vault key, or a value sealed with
	// another key).
	MissingSecrets []string `json:"missing_secrets,omitempty"`
	// ConfigError is why the kept config text of an app assigned here does
	// not load.
	ConfigError string `json:"config_error,omitempty"`
	// NoMatchingHost: the app is assigned here, but neither its assigned
	// roles nor its accessories list the server's name or hostname in hosts:
	// any more (the assignment is older than the text).
	NoMatchingHost bool `json:"no_matching_host,omitempty"`
	// ConflictsWith is the id of the app that holds this app's unit key on
	// the server: another app, of any project, with the same service and
	// destination. The lowest app id holds a key.
	ConflictsWith int64 `json:"conflicts_with,omitempty"`
	// KeyTooLong: the app's name and destination together are longer than
	// a node may report (nodeapi.MaxKeyBytes), so it would run unseen.
	KeyTooLong bool `json:"key_too_long,omitempty"`
}

// Problems is every app left out, in app id order.
type Problems []Problem

// For returns the desired state of the server, and the apps it leaves out
// and why. An app of a nodes project is the server's when a role of it is
// assigned here, or when one of its accessories lists the server in hosts:,
// or, on a server with role node, when a role or an accessory lists "*"
// (whether or not sync has written that role's assignment yet). Units for a node are marked
// Node, so kaji node runs what "*" names there and nowhere else.
// It only reads; pass Queries over the store's ReadDB. A nil vault serves
// only units that read no secrets. Only a database error, or a server that
// does not exist, fails it: one bad app is a Problem.
func For(ctx context.Context, q *db.Queries, v *vault.Vault, serverID int64) (nodeapi.Desired, Problems, error) {
	server, err := q.GetServer(ctx, serverID)
	if err != nil {
		return nodeapi.Desired{}, nil, fmt.Errorf("get server %d: %w", serverID, err)
	}
	rows, err := q.ListNodeAssignmentsForServer(ctx, serverID)
	if err != nil {
		return nodeapi.Desired{}, nil, fmt.Errorf("list assignments of server %d: %w", serverID, err)
	}
	assigned := map[int64]map[string]bool{} // app id -> roles assigned here
	for _, r := range rows {
		if assigned[r.AppID] == nil {
			assigned[r.AppID] = map[string]bool{}
		}
		assigned[r.AppID][r.Role] = true
	}
	apps, nodes, err := nodesApps(ctx, q)
	if err != nil {
		return nodeapi.Desired{}, nil, err
	}

	d := nodeapi.Desired{Units: []nodeapi.Unit{}, Remove: []string{}}
	var problems Problems
	// A node keeps one unit per key, so a key is held by one app: the lowest
	// app id of those that are this server's, whether or not it can run now,
	// so a missing secret never hands the key to another app. Apps are taken
	// in id order to decide it whatever order they were listed in.
	slices.SortFunc(apps, func(a, b db.App) int { return cmp.Compare(a.ID, b.ID) })
	holder := map[string]int64{} // unit key -> app id holding it here
	for _, app := range apps {
		unit, problem, err := build(ctx, q, v, server, app, assigned[app.ID])
		if err != nil {
			return nodeapi.Desired{}, nil, err
		}
		if unit == nil && problem == nil {
			continue // not this server's
		}
		key := nodeapi.Key(app.Service, app.Destination)
		if len(key) > nodeapi.MaxKeyBytes {
			problems = append(problems, Problem{AppID: app.ID, Project: app.ProjectID, Key: key, KeyTooLong: true})
			continue
		}
		if id, taken := holder[key]; taken {
			problems = append(problems, Problem{AppID: app.ID, Project: app.ProjectID, Key: key, ConflictsWith: id})
			continue
		}
		holder[key] = app.ID
		if problem != nil {
			problems = append(problems, *problem)
		} else {
			d.Units = append(d.Units, *unit)
		}
	}
	slices.SortFunc(d.Units, func(a, b nodeapi.Unit) int { return cmp.Compare(a.Key, b.Key) })

	// A key an app of this server holds is never removed, even when that app
	// cannot run now or another project's report names it.
	held := map[string]bool{}
	for key := range holder {
		held[key] = true
	}
	if d.Remove, err = removals(ctx, q, serverID, nodes, apps, held); err != nil {
		return nodeapi.Desired{}, nil, err
	}
	d.Revision = nodeapi.Revision(d)
	return d, problems, nil
}

// nodesApps is every app of every project in nodes mode, and those
// projects' ids.
func nodesApps(ctx context.Context, q *db.Queries) ([]db.App, map[int64]bool, error) {
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list projects: %w", err)
	}
	var apps []db.App
	nodes := map[int64]bool{}
	for _, p := range projects {
		if p.DeployMode != "nodes" {
			continue
		}
		nodes[p.ID] = true
		pa, err := q.ListAppsByProject(ctx, p.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("list apps of project %d: %w", p.ID, err)
		}
		apps = append(apps, pa...)
	}
	return apps, nodes, nil
}

// build makes the app's unit for the server, given the roles assigned here
// (none for an app that may only have an accessory here). It returns neither
// unit nor problem when the app is not this server's.
func build(ctx context.Context, q *db.Queries, v *vault.Vault, server db.Server, app db.App, roles map[string]bool) (*nodeapi.Unit, *Problem, error) {
	problem := &Problem{AppID: app.ID, Project: app.ProjectID, Key: nodeapi.Key(app.Service, app.Destination)}

	files := map[string]string(maps.Clone(app.ConfigFiles))
	if files == nil {
		files = map[string]string{}
	}
	cfg, err := appconfig.Load(files, app.ConfigPath, app.Destination)
	if err != nil {
		if len(roles) == 0 {
			return nil, nil, nil // nothing says this app is the server's
		}
		problem.ConfigError = err.Error()
		return nil, problem, nil
	}

	// On a node, a role listing "*" is the server's whether or not sync has
	// written its assignment yet, as an accessory listing "*" is: so the
	// apps arrive together with a connector, never after it.
	roles = withAllNodesRoles(cfg, roles, server)
	host, ok := hostFor(cfg, roles, server)
	if !ok {
		if len(roles) == 0 {
			return nil, nil, nil
		}
		problem.NoMatchingHost = true
		return nil, problem, nil
	}

	// kaji node resolves "*" before it reads the config: on a unit marked
	// Node it is this host, elsewhere nothing. Secrets, version and
	// connector follow the config as the node will read it. Only a config
	// that lists "*" is marked, as no other resolves differently: the rest
	// keep the fingerprints they had before nodes had a role.
	node := isNode(server) && listsAllNodes(cfg)
	cfg.ResolveAllNodes(host, node)
	secrets, missing, err := openSecrets(ctx, q, v, app.ProjectID, cfg.HostSecrets(host))
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		problem.MissingSecrets = missing
		return nil, problem, nil
	}

	version := "" // accessories only, unless a role runs here
	if hasRoleOn(cfg, host) {
		if version, err = versionOf(ctx, q, app); err != nil {
			return nil, nil, err
		}
	}

	u := nodeapi.Unit{
		Key: problem.Key, Project: app.ProjectID, Host: host, ConfigPath: app.ConfigPath,
		Destination: app.Destination, Files: files, Version: version, Secrets: secrets,
		Redeploys: app.Redeploys, Connector: version == "" && onlyConnectors(cfg, host), Node: node,
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return &u, nil, nil
}

// hostFor is the hosts: entry that names the server, as sync matches it: by
// the server's name, else by its hostname, else, for a server with role
// node, appconfig.AllNodes, which stands for the server's name. It looks in
// roles (those assigned here, and on a node those listing "*") and in every
// accessory.
func hostFor(cfg *appconfig.Config, roles map[string]bool, server db.Server) (string, bool) {
	var hosts []string
	for _, role := range cfg.Roles {
		if roles[role.Name] {
			hosts = append(hosts, role.Hosts...)
		}
	}
	for _, a := range cfg.Accessories {
		hosts = append(hosts, a.Hosts...)
	}
	for _, want := range []string{server.Name, server.Hostname} {
		if slices.Contains(hosts, want) {
			return want, true
		}
	}
	if isNode(server) && slices.Contains(hosts, appconfig.AllNodes) {
		return server.Name, true
	}
	return "", false
}

// withAllNodesRoles is roles plus, on a server with role node, every role of
// cfg that lists appconfig.AllNodes in its hosts. roles is not changed.
func withAllNodesRoles(cfg *appconfig.Config, roles map[string]bool, server db.Server) map[string]bool {
	if !isNode(server) {
		return roles
	}
	var out map[string]bool
	for _, r := range cfg.Roles {
		if roles[r.Name] || !slices.Contains(r.Hosts, appconfig.AllNodes) {
			continue
		}
		if out == nil {
			out = map[string]bool{}
			maps.Copy(out, roles)
		}
		out[r.Name] = true
	}
	if out == nil {
		return roles
	}
	return out
}

// isNode reports whether the server has the node role, which hosts: ["*"]
// names.
func isNode(server db.Server) bool { return server.Role == "node" }

// listsAllNodes reports whether a role or an accessory of cfg lists
// appconfig.AllNodes in its hosts.
func listsAllNodes(cfg *appconfig.Config) bool {
	for _, r := range cfg.Roles {
		if slices.Contains(r.Hosts, appconfig.AllNodes) {
			return true
		}
	}
	return slices.ContainsFunc(cfg.Accessories, func(a appconfig.Accessory) bool {
		return slices.Contains(a.Hosts, appconfig.AllNodes)
	})
}

// hasRoleOn reports whether a role of cfg runs on host, as Kaji's RunHost
// decides it. cfg has had appconfig.AllNodes resolved, as kaji node does.
func hasRoleOn(cfg *appconfig.Config, host string) bool {
	return slices.ContainsFunc(cfg.Roles, func(r appconfig.Role) bool { return r.RunsOn(host) })
}

// onlyConnectors reports whether every accessory of cfg that runs on host,
// of which there is at least one, is a cloudflared tunnel connector. cfg has
// had appconfig.AllNodes resolved.
func onlyConnectors(cfg *appconfig.Config, host string) bool {
	found := false
	for _, a := range cfg.Accessories {
		if !a.RunsOn(host) {
			continue
		}
		if !appconfig.IsTunnelConnector(a.Image) {
			return false
		}
		found = true
	}
	return found
}

// openSecrets opens every named secret of the project. names are as the
// config writes them; each value is looked up under the name sync stores
// (StoredSecretName) and returned under the config's own. missing lists, in
// name order and as stored, those with no value or none that opens; a nil
// vault opens none.
func openSecrets(ctx context.Context, q *db.Queries, v *vault.Vault, projectID int64, names []string) (map[string]string, []string, error) {
	values := map[string]string{}
	if len(names) == 0 {
		return values, nil, nil
	}
	stored := make([]string, len(names))
	for i, n := range names {
		stored[i] = StoredSecretName(n)
	}
	if v == nil {
		return nil, sortedUnique(stored), nil
	}
	rows, err := q.GetSecretValues(ctx, db.GetSecretValuesParams{ProjectID: projectID, Names: stored})
	if err != nil {
		return nil, nil, fmt.Errorf("get secret values of project %d: %w", projectID, err)
	}
	opened := map[string]string{}
	for _, r := range rows {
		value, err := v.Open(projectID, r.Name, r.Nonce, r.Ciphertext)
		if err != nil {
			continue // sealed with another key: as good as missing
		}
		opened[r.Name] = value
	}
	var missing []string
	for i, n := range names {
		value, ok := opened[stored[i]]
		if !ok {
			missing = append(missing, stored[i])
			continue
		}
		values[n] = value
	}
	return values, sortedUnique(missing), nil
}

// StoredSecretName is the name sync records a config's secret name under:
// trimmed and upper-cased. A name sync leaves out, such as one starting
// GITHUB_, has no stored value, so a unit that reads it is left out.
func StoredSecretName(name string) string {
	return strings.ToUpper(strings.Trim(name, " \t\n\v\f\r\x00"))
}

// sortedUnique is names sorted, each once; nil when there are none.
func sortedUnique(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

// versionOf is the app's newest release's version when the app has a version
// file. Without one, releases are named by commit, which is no image tag, so
// the unit runs accessories only.
func versionOf(ctx context.Context, q *db.Queries, app db.App) (string, error) {
	if !app.VersionPath.Valid || app.VersionPath.String == "" {
		return "", nil
	}
	release, err := q.GetLatestRelease(ctx, app.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get latest release of app %d: %w", app.ID, err)
	}
	return release.Version, nil
}

// removals is the keys this server reported, not yet removed, whose project
// still exists in nodes mode (nodes) and has no app by that key any more
// (apps: every app of those projects), sorted. A key
// held by an app of this server (of any project, running or not) is never
// removed.
func removals(ctx context.Context, q *db.Queries, serverID int64, nodes map[int64]bool, apps []db.App, held map[string]bool) ([]string, error) {
	reports, err := q.ListUnitReportsForServer(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("list unit reports of server %d: %w", serverID, err)
	}
	keys := map[int64]map[string]bool{} // project -> its apps' keys
	for _, a := range apps {
		if keys[a.ProjectID] == nil {
			keys[a.ProjectID] = map[string]bool{}
		}
		keys[a.ProjectID][nodeapi.Key(a.Service, a.Destination)] = true
	}
	remove := []string{}
	for _, r := range reports {
		if r.Status == nodeapi.StatusRemoved || held[r.UnitKey] || !nodes[r.ProjectID] {
			continue
		}
		if !keys[r.ProjectID][r.UnitKey] && !slices.Contains(remove, r.UnitKey) {
			remove = append(remove, r.UnitKey)
		}
	}
	slices.Sort(remove)
	return remove, nil
}
