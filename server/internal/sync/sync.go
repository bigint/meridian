// Package sync reads a project's infrastructure repository from its Git host,
// parses its Kaji configs, and records what should run where: apps, their
// assignments to servers, their releases and the secret names they read.
//
// Every read of the Git host happens before the one write transaction:
// SQLite has one writer, and a write lock held across hundreds of API calls
// would stall every snapshot and sign-in until they were done. See
// contributing/architecture.md, "What should run comes from Git".
//
// The package shares its name with the standard library's; a file that needs
// both imports this one as gitsync.
package sync

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	History = 20 // commits read per release source
	// UnsyncedAfter is how long a project may go without its repository being
	// read before what the board shows as Git's may be out of date.
	UnsyncedAfter = 2 * time.Minute
)

// Kinds are the values of an app's kind: what New app can make, and
// "accessories" for a config that only runs accessories. A config labels its
// own with meridian.kind; one with no roles and an accessory is "accessories"
// without the label.
var Kinds = []string{"image", "static", "node", "rails", "other", "accessories"}

// BuildOnPushLabel is the label New app writes into a nodes project's config
// for an app Meridian builds: "true" starts the app with Build on push and
// Deploy on push on, when sync first reads it. From then on the switches are
// the operator's, label or not.
const BuildOnPushLabel = "meridian.build_on_push"

// maxText is the most bytes of text from the repository or the parser that is
// stored in one column or JSON value: a commit message's first line, its
// author, a version, a config error's class, file and message, and what a
// parsed config names (see capResult).
const maxText = 500

// Parser parses Kaji configs: appconfigs.Parser, or a counting one in tests.
type Parser interface {
	Parse(ctx context.Context, files map[string]string, entries []appconfigs.Entry) ([]appconfigs.Result, error)
}

// Syncer syncs projects. One sync of a project runs at a time; the scheduler
// sees to that. It is held by pointer and never copied: it keeps what the
// polls of workflow runs have seen.
type Syncer struct {
	Store  *store.Store
	Git    githost.Host
	Parser Parser
	Now    func() time.Time
	Log    *slog.Logger
	// Changed, when set, is told that a sync or a workflow run changed what
	// the pages show, so open pages can refresh.
	Changed func()
	// PollBuilds, when set, runs after each sync that succeeds: builds.Poll,
	// which queues builds of the project's apps whose source repos moved on.
	// It is a func, as package builds deploys through actions, which
	// imports this package.
	PollBuilds func(ctx context.Context, projectID int64) error

	marks runMarks

	// failBeforeCommit, when set, fails the write transaction at its end.
	failBeforeCommit func() error
}

func (s *Syncer) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

// appKey names an app within its project: its config and destination ("" for
// none).
type appKey struct{ configPath, destination string }

// appPlan is one config that parsed: its app's columns as they are to be
// written, and the releases fetched for it, newest first.
type appPlan struct {
	app         db.App
	configFiles store.StringMap // the text appconfig.Load needs for the app
	releases    []release
	// hadReleases is whether the app had releases before this sync: the
	// first look at an app's history is no deploy.
	hadReleases bool
}

type release struct {
	version, commitSHA, author, message string
	committedAt                         time.Time
}

// Sync reads the project's repository at its branch head and records what it
// describes. It returns false when there was nothing to do (the head was
// synced) or the project no longer exists, and true when it wrote. A Git host
// failure returns the *githost.Error with nothing written. force syncs an
// unchanged head.
func (s *Syncer) Sync(ctx context.Context, projectID int64, force bool) (bool, error) {
	project, err := db.New(s.Store.ReadDB()).GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sync: read project %d: %w", projectID, err)
	}
	repo := repoOf(project)

	head, err := s.Git.HeadSHA(ctx, repo)
	if err != nil {
		return false, err
	}
	if !force && project.LastSyncedSha.Valid && head == project.LastSyncedSha.String {
		return false, nil
	}

	tree, entries, files, err := s.readConfigs(ctx, repo, head, project.ConfigGlobs)
	if err != nil {
		return false, err
	}

	var results []appconfigs.Result
	if len(entries) > 0 {
		results, err = s.Parser.Parse(ctx, files, entries)
		if err != nil {
			return false, fmt.Errorf("sync: parse %s: %w", project.RepoFullName, err)
		}
		if len(results) != len(entries) {
			return false, fmt.Errorf("sync: the parser answered %d configs of %d", len(results), len(entries))
		}
		// Before anything reads or writes on its account: a config refused
		// here is that config's error, and keeps its app as it was.
		checkResults(entries, results)
		if project.DeployMode != NodesMode {
			refuseAllNodes(entries, results)
		}
	}

	plans, err := s.planApps(ctx, project, repo, tree, files, entries, results)
	if err != nil {
		return false, err
	}

	written := true
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		current, err := q.GetProject(ctx, projectID)
		if errors.Is(err, sql.ErrNoRows) {
			written = false
			return nil
		} else if err != nil {
			return fmt.Errorf("read project: %w", err)
		}
		now := s.now()
		servers := newServerFinder(q, now)
		nodes := current.DeployMode == NodesMode
		for _, plan := range plans {
			if err := recordApp(ctx, q, servers, plan, nodes, now); err != nil {
				return err
			}
		}
		// A config that fails to parse keeps its app, with its deploys and
		// releases, until it parses again; only a config gone from Git goes.
		named := map[appKey]bool{}
		for _, e := range entries {
			named[entryKey(e)] = true
		}
		apps, err := q.ListAppsByProject(ctx, projectID)
		if err != nil {
			return fmt.Errorf("list apps: %w", err)
		}
		for _, app := range apps {
			if !named[appKey{app.ConfigPath, app.Destination}] {
				if err := RemoveApp(ctx, q, app.ID); err != nil {
					return err
				}
			}
		}
		if err := recordSecretNames(ctx, q, projectID, now); err != nil {
			return err
		}
		configErrors := store.ConfigErrors{}
		for _, r := range results {
			if r.Error != nil {
				e := *r.Error
				e.Class, e.Message = capText(e.Class), capText(e.Message)
				if e.File != nil {
					file := capText(*e.File)
					e.File = &file
				}
				configErrors = append(configErrors, e)
			}
		}
		err = q.RecordSync(ctx, db.RecordSyncParams{
			LastSyncedSha: sql.NullString{String: head, Valid: true},
			SyncedAt:      store.NullTime{Time: store.Time{Time: now}, Valid: true},
			UpdatedAt:     store.Time{Time: now},
			ConfigErrors:  configErrors,
			ID:            projectID,
		})
		if err != nil {
			return fmt.Errorf("record sync: %w", err)
		}
		if s.failBeforeCommit != nil {
			return s.failBeforeCommit()
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("sync: write %s at %s: %w", project.RepoFullName, head, err)
	}
	return written, nil
}

func repoOf(p db.Project) githost.Repo {
	return githost.Repo{FullName: p.RepoFullName, Branch: p.DefaultBranch, InstallationID: p.InstallationID.Int64}
}

// readConfigs reads the tree at head and the configs in it that match globs:
// the tree as path to blob SHA, the parser's entries (each base config with
// each destination, bases sorted), and the files they need.
func (s *Syncer) readConfigs(ctx context.Context, repo githost.Repo, head string, globs []string) (map[string]string, []appconfigs.Entry, map[string]string, error) {
	listed, err := s.Git.Tree(ctx, repo, head)
	if err != nil {
		return nil, nil, nil, err
	}
	tree := make(map[string]string, len(listed))
	paths := make([]string, 0, len(listed))
	for _, e := range listed {
		tree[e.Path] = e.SHA
		paths = append(paths, e.Path)
	}

	configs := ConfigPaths(globs, paths)
	var entries []appconfigs.Entry
	files := map[string]string{}
	for _, base := range slices.Sorted(maps.Keys(configs)) {
		needed := []string{base}
		for _, destination := range configs[base] {
			entry := appconfigs.Entry{Path: base}
			if destination != "" {
				file := DestinationPath(base, destination)
				if _, ok := tree[file]; !ok || !validDestination(destination) {
					continue
				}
				entry.Destination = &destination
				needed = append(needed, file)
			}
			entries = append(entries, entry)
		}
		for _, path := range needed {
			if _, done := files[path]; done {
				continue
			}
			content, err := s.Git.Blob(ctx, repo, tree[path])
			if err != nil {
				return nil, nil, nil, err
			}
			files[path] = content
		}
	}
	return tree, entries, files, nil
}

func entryKey(e appconfigs.Entry) appKey {
	if e.Destination == nil {
		return appKey{e.Path, ""}
	}
	return appKey{e.Path, *e.Destination}
}

// planApps takes each config that parsed as its app's columns, and reads the
// releases due: the commits to its release source that it has no release
// for, with the version file at each. It reads but never writes.
func (s *Syncer) planApps(ctx context.Context, project db.Project, repo githost.Repo, tree, files map[string]string, entries []appconfigs.Entry, results []appconfigs.Result) ([]*appPlan, error) {
	q := db.New(s.Store.ReadDB())
	existing, err := q.ListAppsByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("sync: list apps: %w", err)
	}
	apps := make(map[appKey]db.App, len(existing))
	for _, a := range existing {
		apps[appKey{a.ConfigPath, a.Destination}] = a
	}
	commitRows, err := q.ListReleaseCommitsByProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("sync: list releases: %w", err)
	}
	known := map[int64]map[string]bool{}
	for _, r := range commitRows {
		if known[r.AppID] == nil {
			known[r.AppID] = map[string]bool{}
		}
		known[r.AppID][r.CommitSha] = true
	}

	var plans []*appPlan
	commits := map[*appPlan][]githost.Commit{}
	var reads []githost.FileRef
	for i, result := range results {
		if result.Error != nil {
			continue
		}
		// The entry, not the parser's echo of it, names the app: the entry is
		// what sync asked for, whatever the answer says.
		key := entryKey(entries[i])
		plan := &appPlan{app: assignConfig(project.ID, key, result, tree), configFiles: configFilesOf(key, files)}
		plans = append(plans, plan)

		found, exists := apps[key]
		plan.hadReleases = exists && len(known[found.ID]) > 0
		due := !exists || !maps.Equal(plan.app.SourceShas, found.SourceShas) || len(known[found.ID]) == 0
		if !due {
			continue
		}
		listed, err := s.Git.Commits(ctx, repo, releaseSource(plan.app), History)
		if err != nil {
			return nil, err
		}
		var fresh []githost.Commit
		for _, c := range listed {
			if !exists || !known[found.ID][c.SHA] {
				fresh = append(fresh, c)
			}
		}
		commits[plan] = fresh
		if plan.app.VersionPath.Valid {
			for _, c := range fresh {
				reads = append(reads, githost.FileRef{SHA: c.SHA, Path: plan.app.VersionPath.String})
			}
		}
	}

	// Every app's version files at once, a hundred to a GraphQL request.
	var texts map[githost.FileRef]*string
	if len(reads) > 0 {
		if texts, err = s.Git.FilesAt(ctx, repo, reads); err != nil {
			return nil, err
		}
	}
	for _, plan := range plans {
		for _, c := range commits[plan] {
			plan.releases = append(plan.releases, releaseOf(plan.app, c, texts))
		}
	}
	return plans, nil
}

// assignConfig is the app's columns as the parsed config sets them
// (App#assign_config).
func assignConfig(projectID int64, key appKey, r appconfigs.Result, tree map[string]string) db.App {
	app := db.App{
		ProjectID:   projectID,
		ConfigPath:  key.configPath,
		Destination: key.destination,
		Service:     r.Service,
		Image:       sql.NullString{String: r.Image, Valid: r.Image != ""},
		Hostnames:   r.Hostnames,
		Roles:       r.Roles,
		Accessories: r.Accessories,
		SecretNames: r.Secrets,
		Kind:        "other",
		SourceShas:  store.StringMap{key.configPath: tree[key.configPath]},
	}
	if key.destination != "" {
		file := DestinationPath(key.configPath, key.destination)
		app.SourceShas[file] = tree[file]
	}
	version := VersionPath(key.configPath, key.destination)
	if blob, ok := tree[version]; ok {
		app.VersionPath = sql.NullString{String: version, Valid: true}
		app.SourceShas[version] = blob
	}
	// Git is the record: a label taken out of the config clears it.
	if kind := r.Labels["meridian.kind"]; slices.Contains(Kinds, kind) {
		app.Kind = kind
	}
	// A config with no roles has nothing to deploy: it only runs accessories.
	if len(r.Roles) == 0 && len(r.Accessories) > 0 {
		app.Kind = "accessories"
	}
	if source := r.Labels["meridian.source"]; strings.TrimSpace(source) != "" {
		app.SourceRepo = sql.NullString{String: source, Valid: true}
	}
	// Read only when the app is new: see recordApp.
	if r.Labels[BuildOnPushLabel] == "true" && app.SourceRepo.Valid {
		app.BuildOnPush, app.DeployOnPush = true, true
	}
	return app
}

// configFilesOf is the files appconfig.Load needs for an app: its base config
// and, with a destination, that overlay. Never the version file.
func configFilesOf(key appKey, files map[string]string) store.StringMap {
	out := store.StringMap{key.configPath: files[key.configPath]}
	if key.destination != "" {
		file := DestinationPath(key.configPath, key.destination)
		out[file] = files[file]
	}
	return out
}

// releaseSource is the file whose commits are the app's releases: its version
// file, else its destination file, else its config.
func releaseSource(app db.App) string {
	switch {
	case app.VersionPath.Valid:
		return app.VersionPath.String
	case app.Destination != "":
		return DestinationPath(app.ConfigPath, app.Destination)
	}
	return app.ConfigPath
}

// releaseOf is the release a commit makes: named by the version file's text
// at that commit, or by the short SHA where the file is blank, missing, or
// not kept at all.
func releaseOf(app db.App, c githost.Commit, texts map[githost.FileRef]*string) release {
	version := c.SHA[:min(7, len(c.SHA))]
	if app.VersionPath.Valid {
		if text := texts[githost.FileRef{SHA: c.SHA, Path: app.VersionPath.String}]; text != nil {
			if trimmed := strip(*text); strings.TrimSpace(trimmed) != "" {
				version = capText(trimmed)
			}
		}
	}
	line, _, _ := strings.Cut(c.Message, "\n")
	return release{
		version:     version,
		commitSHA:   c.SHA,
		author:      capText(c.Author),
		message:     capText(strip(line)),
		committedAt: c.CommittedAt,
	}
}

// recordApp writes one parsed app, its assignments and its new releases
// (App#record_config). In a nodes project, the newest new release is also a
// deploy, unless Meridian already recorded one at its commit.
func recordApp(ctx context.Context, q *db.Queries, servers *serverFinder, plan *appPlan, nodes bool, now time.Time) error {
	a := plan.app
	name := words.AppName(a.Service, a.Destination)
	found, err := q.GetAppByConfig(ctx, db.GetAppByConfigParams{ProjectID: a.ProjectID, ConfigPath: a.ConfigPath, Destination: a.Destination})
	var id int64
	var stored store.StringMap
	touched := store.Time{Time: now} // for a new app, or one whose columns changed
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id, err = q.CreateApp(ctx, db.CreateAppParams{
			ProjectID: a.ProjectID, Service: a.Service, ConfigPath: a.ConfigPath, Destination: a.Destination,
			Kind: a.Kind, Image: a.Image, Hostnames: a.Hostnames, Roles: a.Roles, Accessories: a.Accessories,
			SecretNames: a.SecretNames, VersionPath: a.VersionPath, SourceShas: a.SourceShas, SourceRepo: a.SourceRepo,
			CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
		})
		if err != nil {
			return fmt.Errorf("create app %s: %w", name, err)
		}
		// New app's builds start on, only where Meridian's servers deploy.
		if nodes && a.BuildOnPush {
			if err := q.SetAppSwitches(ctx, db.SetAppSwitchesParams{BuildOnPush: true, DeployOnPush: true, ID: id}); err != nil {
				return fmt.Errorf("switch on builds of app %s: %w", name, err)
			}
		}
	case err != nil:
		return fmt.Errorf("read app %s: %w", name, err)
	default:
		id = found.ID
		stored, touched = found.ConfigFiles, found.UpdatedAt
		// Its updated_at moves only when a column changed, as a save! does.
		if configChanged(found, a) {
			touched = store.Time{Time: now}
			err = q.UpdateAppConfig(ctx, db.UpdateAppConfigParams{
				Service: a.Service, Kind: a.Kind, Image: a.Image, Hostnames: a.Hostnames, Roles: a.Roles,
				Accessories: a.Accessories, SecretNames: a.SecretNames, VersionPath: a.VersionPath,
				SourceShas: a.SourceShas, SourceRepo: a.SourceRepo, UpdatedAt: store.Time{Time: now}, ID: id,
			})
			if err != nil {
				return fmt.Errorf("update app %s: %w", name, err)
			}
		}
	}

	// The text a node loads the app from, kept whenever the app parsed. It is
	// bookkeeping: it moves updated_at only along with a changed column.
	if !maps.Equal(stored, plan.configFiles) {
		if err := q.SetAppConfigFiles(ctx, db.SetAppConfigFilesParams{ConfigFiles: plan.configFiles, UpdatedAt: touched, ID: id}); err != nil {
			return fmt.Errorf("store config of app %s: %w", name, err)
		}
	}
	if err := recordAssignments(ctx, q, servers, id, a.Roles, nodes, now); err != nil {
		return fmt.Errorf("assign app %s: %w", name, err)
	}
	// Oldest first, so the newest of commits in the same second has the
	// highest id.
	for i := len(plan.releases) - 1; i >= 0; i-- {
		r := plan.releases[i]
		err := q.CreateRelease(ctx, db.CreateReleaseParams{
			AppID: id, Version: r.version, CommitSha: r.commitSHA,
			Author:      sql.NullString{String: r.author, Valid: r.author != ""},
			CommittedAt: store.Time{Time: r.committedAt},
			Message:     sql.NullString{String: r.message, Valid: true},
			CreatedAt:   store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
		})
		if err != nil {
			return fmt.Errorf("record release %s of %s: %w", r.commitSHA, name, err)
		}
	}
	// An app with no version file has no version a node reports, so a
	// deploy of its release would never settle.
	if nodes && plan.hadReleases && len(plan.releases) > 0 && a.Kind != "accessories" && a.VersionPath.Valid {
		if err := recordPush(ctx, q, id, plan.releases[0], now); err != nil {
			return fmt.Errorf("record deploy of %s: %w", name, err)
		}
	}
	return nil
}

// recordPush makes a release a nodes project's nodes will deploy into a
// deploy, for an app assigned a server, in the transaction that records the release, so the deploy is
// there before desired state can change. A push no Meridian action made has
// no actor; a commit Meridian made already has its deploy.
func recordPush(ctx context.Context, q *db.Queries, appID int64, r release, now time.Time) error {
	// With no server, no node would take it up and it would wait forever,
	// as a redeploy of such an app is refused.
	assigned, err := q.ListAssignmentsByApp(ctx, appID)
	if err != nil {
		return err
	}
	if len(assigned) == 0 {
		return nil
	}
	_, err = q.GetDeployByCommit(ctx, db.GetDeployByCommitParams{AppID: appID, CommitSha: r.commitSHA})
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = q.CreateDeploy(ctx, db.CreateDeployParams{
		AppID: appID, Kind: "deploy", Version: r.version, CommitSha: r.commitSHA, Status: "pending",
		CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
	})
	return err
}

// configChanged compares the columns a config sets.
func configChanged(was, now db.App) bool {
	return was.Service != now.Service || was.Kind != now.Kind || was.Image != now.Image ||
		was.VersionPath != now.VersionPath || was.SourceRepo != now.SourceRepo ||
		!sameJSON(was.Hostnames, now.Hostnames) || !sameJSON(was.Roles, now.Roles) ||
		!sameJSON(was.Accessories, now.Accessories) || !sameJSON(was.SecretNames, now.SecretNames) ||
		!sameJSON(was.SourceShas, now.SourceShas)
}

// sameJSON compares two JSON columns as they would be written.
func sameJSON(a, b driver.Valuer) bool {
	av, aErr := a.Value()
	bv, bErr := b.Value()
	return aErr == nil && bErr == nil && av == bv
}

type assignment struct {
	serverID int64
	role     string
}

// allNodesError is the config error of hosts: ["*"] in a project its own CI
// deploys: there is no set of nodes for it to name.
const allNodesError = `hosts: ["*"] works only in a project deploying with Meridian's servers`

// refuseAllNodes makes each config that lists appconfig.AllNodes in a role's
// or an accessory's hosts that config's error, keeping its app as it was.
func refuseAllNodes(entries []appconfigs.Entry, results []appconfigs.Result) {
	for i := range results {
		r := &results[i]
		if r.Error != nil || !listsAllNodes(*r) {
			continue
		}
		file := entries[i].Path
		*r = appconfigs.Result{
			Path: entries[i].Path, Destination: entries[i].Destination,
			Error: &store.ConfigError{Class: refusedClass, Message: allNodesError, File: &file},
		}
	}
}

func listsAllNodes(r appconfigs.Result) bool {
	for _, role := range r.Roles {
		if slices.Contains(role.Hosts, appconfig.AllNodes) {
			return true
		}
	}
	for _, a := range r.Accessories {
		if slices.Contains(a.Hosts, appconfig.AllNodes) {
			return true
		}
	}
	return false
}

// recordAssignments makes the app's assignments exactly one per role and
// host. Every server is found or made before any assignment is written, as
// ServerForHost reads which servers have one. In a nodes project the host
// appconfig.AllNodes is every server with role node, as they are now; the
// next sync follows a change of role. Elsewhere it names no server (the
// config is refused before it gets here, unless the mode changed meanwhile).
func recordAssignments(ctx context.Context, q *db.Queries, servers *serverFinder, appID int64, roles store.Roles, nodes bool, now time.Time) error {
	var wanted []assignment
	want := map[assignment]bool{}
	add := func(serverID int64, role string) {
		if a := (assignment{serverID, role}); !want[a] {
			want[a] = true
			wanted = append(wanted, a)
		}
	}
	var nodeServers []db.Server
	listed := false
	for _, role := range roles {
		for _, host := range role.Hosts {
			if host == appconfig.AllNodes {
				if !nodes {
					continue
				}
				if !listed {
					var err error
					if nodeServers, err = q.ListNodeServers(ctx); err != nil {
						return fmt.Errorf("list nodes: %w", err)
					}
					listed = true
				}
				for _, s := range nodeServers {
					add(s.ID, role.Name)
				}
				continue
			}
			serverID, err := servers.forHost(ctx, host)
			if err != nil {
				return err
			}
			add(serverID, role.Name)
		}
	}
	existing, err := q.ListAssignmentsByApp(ctx, appID)
	if err != nil {
		return fmt.Errorf("list assignments: %w", err)
	}
	have := map[assignment]bool{}
	for _, e := range existing {
		a := assignment{e.ServerID, e.Role}
		have[a] = true
		if !want[a] {
			if err := q.DeleteAssignment(ctx, e.ID); err != nil {
				return fmt.Errorf("delete assignment: %w", err)
			}
			servers.unassigned()
		}
	}
	for _, a := range wanted {
		if have[a] {
			continue
		}
		err := q.CreateAssignment(ctx, db.CreateAssignmentParams{
			AppID: appID, ServerID: a.serverID, Role: a.role, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
		})
		if err != nil {
			return fmt.Errorf("create assignment: %w", err)
		}
		servers.assigned(a.serverID)
	}
	return nil
}

// RemoveApp deletes an app gone from Git: its deploys, then its releases and
// assignments, clears it from the placements that named it, then the app.
func RemoveApp(ctx context.Context, q *db.Queries, appID int64) error {
	steps := []struct {
		what string
		run  func(context.Context, int64) error
	}{
		{"deploys", q.DeleteDeploysByApp},
		{"releases", q.DeleteReleasesByApp},
		{"assignments", q.DeleteAssignmentsByApp},
		{"placements", func(ctx context.Context, id int64) error {
			return q.ClearPlacementsApp(ctx, sql.NullInt64{Int64: id, Valid: true})
		}},
		{"app", q.DeleteApp},
	}
	for _, step := range steps {
		if err := step.run(ctx, appID); err != nil {
			return fmt.Errorf("remove app %d: %s: %w", appID, step.what, err)
		}
	}
	return nil
}

// Unsynced: Meridian hasn't read the repository for more than UnsyncedAfter,
// because the host fails or the sync doesn't finish, so what the board shows
// as Git's may be out of date. A project on its first sync gets the same grace.
func Unsynced(checkedAt store.NullTime, createdAt store.Time, now time.Time) bool {
	last := createdAt.Time
	if checkedAt.Valid {
		last = checkedAt.Time.Time
	}
	return last.Before(now.Add(-UnsyncedAfter))
}

// strip trims ASCII whitespace and NUL off both ends of s.
func strip(s string) string { return strings.Trim(s, " \t\n\v\f\r\x00") }

// capText is untrusted text as it is stored: valid UTF-8, at most maxText
// bytes, cut at a character's start.
func capText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= maxText {
		return s
	}
	cut := maxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
