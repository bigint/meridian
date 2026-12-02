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

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// Problem is why one app assigned to the server is left out of its desired
// state. Exactly one of MissingSecrets, ConfigError and NoMatchingHost is set.
// It never holds a secret's value.
type Problem struct {
	AppID   int64  `json:"app_id"`
	Project int64  `json:"project"`
	Key     string `json:"key"`
	// MissingSecrets are names the config reads that Meridian has no value
	// for, or cannot open (no vault key, or a value sealed with another key).
	MissingSecrets []string `json:"missing_secrets,omitempty"`
	// ConfigError is why the app's kept config text does not load.
	ConfigError string `json:"config_error,omitempty"`
	// NoMatchingHost: none of the roles assigned here lists the server's name
	// or hostname in hosts: any more (the assignment is older than the text).
	NoMatchingHost bool `json:"no_matching_host,omitempty"`
}

// Problems is every app left out, in app id order.
type Problems []Problem

// For returns the desired state of the server, and the apps it leaves out
// and why. It only reads; pass Queries over the store's ReadDB. A nil vault
// serves only units that read no secrets. Only a database error, or a server
// that does not exist, fails it: one bad app is a Problem.
func For(ctx context.Context, q *db.Queries, v *vault.Vault, serverID int64) (nodeapi.Desired, Problems, error) {
	server, err := q.GetServer(ctx, serverID)
	if err != nil {
		return nodeapi.Desired{}, nil, fmt.Errorf("get server %d: %w", serverID, err)
	}
	rows, err := q.ListNodeAssignmentsForServer(ctx, serverID)
	if err != nil {
		return nodeapi.Desired{}, nil, fmt.Errorf("list assignments of server %d: %w", serverID, err)
	}

	d := nodeapi.Desired{Units: []nodeapi.Unit{}, Remove: []string{}}
	var problems Problems
	// Rows come ordered by app id, one per role: group them by app.
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].AppID == rows[start].AppID {
			end++
		}
		app := rows[start:end]
		start = end

		unit, problem, err := build(ctx, q, v, server, app)
		if err != nil {
			return nodeapi.Desired{}, nil, err
		}
		if problem != nil {
			problems = append(problems, *problem)
			continue
		}
		d.Units = append(d.Units, unit)
	}
	slices.SortFunc(d.Units, func(a, b nodeapi.Unit) int { return cmp.Compare(a.Key, b.Key) })

	served := map[string]bool{}
	for _, u := range d.Units {
		served[u.Key] = true
	}
	if d.Remove, err = removals(ctx, q, serverID, served); err != nil {
		return nodeapi.Desired{}, nil, err
	}
	d.Revision = nodeapi.Revision(d)
	return d, problems, nil
}

// build makes one app's unit from its assignment rows (one per role on this
// server), or says why it cannot.
func build(ctx context.Context, q *db.Queries, v *vault.Vault, server db.Server, rows []db.ListNodeAssignmentsForServerRow) (nodeapi.Unit, *Problem, error) {
	row := rows[0]
	problem := &Problem{AppID: row.AppID, Project: row.ProjectID, Key: nodeapi.Key(row.Service, row.Destination)}

	files := map[string]string(maps.Clone(row.ConfigFiles))
	if files == nil {
		files = map[string]string{}
	}
	cfg, err := appconfig.Load(files, row.ConfigPath, row.Destination)
	if err != nil {
		problem.ConfigError = err.Error()
		return nodeapi.Unit{}, problem, nil
	}

	host, ok := hostFor(cfg, rows, server)
	if !ok {
		problem.NoMatchingHost = true
		return nodeapi.Unit{}, problem, nil
	}

	secrets, missing, err := openSecrets(ctx, q, v, row.ProjectID, cfg.Secrets())
	if err != nil {
		return nodeapi.Unit{}, nil, err
	}
	if len(missing) > 0 {
		problem.MissingSecrets = missing
		return nodeapi.Unit{}, problem, nil
	}

	version, err := versionOf(ctx, q, row)
	if err != nil {
		return nodeapi.Unit{}, nil, err
	}

	u := nodeapi.Unit{
		Key: problem.Key, Project: row.ProjectID, Host: host, ConfigPath: row.ConfigPath,
		Destination: row.Destination, Files: files, Version: version, Secrets: secrets,
		Redeploys: row.Redeploys,
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u, nil, nil
}

// hostFor is the hosts: entry of a role assigned here that names the server,
// as sync matched it: by the server's name, else by its hostname.
func hostFor(cfg *appconfig.Config, rows []db.ListNodeAssignmentsForServerRow, server db.Server) (string, bool) {
	assigned := map[string]bool{}
	for _, r := range rows {
		assigned[r.Role] = true
	}
	var hosts []string
	for _, role := range cfg.Roles {
		if assigned[role.Name] {
			hosts = append(hosts, role.Hosts...)
		}
	}
	for _, want := range []string{server.Name, server.Hostname} {
		if slices.Contains(hosts, want) {
			return want, true
		}
	}
	return "", false
}

// openSecrets opens every named secret of the project. missing lists, in
// name order, those with no value or none that opens; a nil vault opens none.
func openSecrets(ctx context.Context, q *db.Queries, v *vault.Vault, projectID int64, names []string) (map[string]string, []string, error) {
	values := map[string]string{}
	if len(names) == 0 {
		return values, nil, nil
	}
	if v == nil {
		return nil, names, nil
	}
	rows, err := q.GetSecretValues(ctx, db.GetSecretValuesParams{ProjectID: projectID, Names: names})
	if err != nil {
		return nil, nil, fmt.Errorf("get secret values of project %d: %w", projectID, err)
	}
	for _, r := range rows {
		value, err := v.Open(projectID, r.Name, r.Nonce, r.Ciphertext)
		if err != nil {
			continue // sealed with another key: as good as missing
		}
		values[r.Name] = value
	}
	var missing []string
	for _, n := range names {
		if _, ok := values[n]; !ok {
			missing = append(missing, n)
		}
	}
	return values, missing, nil
}

// versionOf is the app's newest release's version when the app has a version
// file. Without one, releases are named by commit, which is no image tag, so
// the unit runs accessories only.
func versionOf(ctx context.Context, q *db.Queries, row db.ListNodeAssignmentsForServerRow) (string, error) {
	if !row.VersionPath.Valid || row.VersionPath.String == "" {
		return "", nil
	}
	release, err := q.GetLatestRelease(ctx, row.AppID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get latest release of app %d: %w", row.AppID, err)
	}
	return release.Version, nil
}

// removals is the keys this server reported, not yet removed, whose project
// is still nodes and has no app by that key any more, sorted. A key this
// server is still served (by another project's app) is never removed.
func removals(ctx context.Context, q *db.Queries, serverID int64, served map[string]bool) ([]string, error) {
	reports, err := q.ListUnitReportsForServer(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("list unit reports of server %d: %w", serverID, err)
	}
	// keysOf caches each project's current keys; nil means the project is
	// gone or not nodes, so nothing of it is removed.
	keysOf := map[int64]map[string]bool{}
	remove := []string{}
	for _, r := range reports {
		if r.Status == nodeapi.StatusRemoved || served[r.UnitKey] {
			continue
		}
		keys, seen := keysOf[r.ProjectID]
		if !seen {
			if keys, err = projectKeys(ctx, q, r.ProjectID); err != nil {
				return nil, err
			}
			keysOf[r.ProjectID] = keys
		}
		if keys != nil && !keys[r.UnitKey] && !slices.Contains(remove, r.UnitKey) {
			remove = append(remove, r.UnitKey)
		}
	}
	slices.Sort(remove)
	return remove, nil
}

// projectKeys is the unit keys of every app the project has now, or nil when
// the project is gone or not in nodes mode.
func projectKeys(ctx context.Context, q *db.Queries, projectID int64) (map[string]bool, error) {
	project, err := q.GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get project %d: %w", projectID, err)
	}
	if project.DeployMode != "nodes" {
		return nil, nil
	}
	apps, err := q.ListAppsByProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list apps of project %d: %w", projectID, err)
	}
	keys := map[string]bool{}
	for _, a := range apps {
		keys[nodeapi.Key(a.Service, a.Destination)] = true
	}
	return keys, nil
}
