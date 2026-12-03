package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/tunnels"
	"github.com/bigint/meridian/server/internal/words"
)

const (
	// releaseHistory is how many releases an app's page lists, and
	// buildHistory how many builds.
	releaseHistory = 20
	buildHistory   = 20
)

var commitish = regexp.MustCompile(`\A[0-9a-fA-F]{7,40}\z`)

// versionURL: a version that is a commit of the app's source repository links
// to that commit; any other version, such as a v2 tag, to the infra commit
// that set it.
func (s *server) versionURL(repo, sourceRepo, version, commitSha string) string {
	if sourceRepo != "" && commitish.MatchString(version) {
		return s.Git.CommitURL(sourceRepo, version)
	}
	return s.Git.CommitURL(repo, commitSha)
}

func (s *server) ListApps(ctx context.Context, req ListAppsRequestObject) (ListAppsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	apps, err := q.ListDeployableAppsWithProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	releases, err := q.ListLatestReleaseInfo(ctx)
	if err != nil {
		return nil, fmt.Errorf("latest releases: %w", err)
	}
	latest := map[int64]db.ListLatestReleaseInfoRow{}
	for _, r := range releases {
		latest[r.AppID] = r
	}
	query := strings.ToLower(trimQuery(orZero(req.Params.Q)))
	out := AppList{Apps: []AppSummary{}}
	for _, a := range apps {
		if query != "" && !strings.Contains(strings.ToLower(a.Service), query) && !strings.Contains(strings.ToLower(a.Destination), query) {
			continue
		}
		sum := AppSummary{
			Id: a.ID, Name: words.AppName(a.Service, a.Destination), Service: a.Service, Destination: a.Destination,
			Kind: a.Kind, ConfigPath: a.ConfigPath, Hostnames: nonNil(a.Hostnames),
			Project: NamedRef{Id: a.ProjectID, Name: a.ProjectName},
		}
		if r, ok := latest[a.ID]; ok {
			info := s.releaseInfo(r.ID, a.RepoFullName, a.SourceRepo.String, r.Version, r.CommitSha, r.CommittedAt, r.Author, r.Message)
			sum.Release = &info
		}
		out.Apps = append(out.Apps, sum)
	}
	slices.SortStableFunc(out.Apps, func(x, y AppSummary) int {
		return cmp.Or(cmp.Compare(x.Service, y.Service), cmp.Compare(x.Destination, y.Destination))
	})
	return ListApps200JSONResponse(out), nil
}

func (s *server) releaseInfo(id int64, repo, sourceRepo, version, sha string, at store.Time, author, message sql.NullString) ReleaseInfo {
	return ReleaseInfo{
		Id: id, Version: version, CommitSha: sha, CommittedAt: at.Time.UTC(),
		Author: nullString(author), Message: nullString(message),
		Url: s.versionURL(repo, sourceRepo, version, sha),
	}
}

func (s *server) GetApp(ctx context.Context, req GetAppRequestObject) (GetAppResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	a, err := q.GetAppWithProject(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetApp404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get app: %w", err)
	}
	project, err := q.GetProject(ctx, a.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	rows, err := q.ListReleasesByApp(ctx, db.ListReleasesByAppParams{AppID: a.ID, Limit: releaseHistory})
	if err != nil {
		return nil, fmt.Errorf("list releases: %w", err)
	}
	releases := make([]ReleaseInfo, 0, len(rows))
	for _, r := range rows {
		releases = append(releases, s.releaseInfo(r.ID, a.RepoFullName, a.SourceRepo.String, r.Version, r.CommitSha, r.CommittedAt, r.Author, r.Message))
	}
	b, err := fleet.Load(ctx, q, fleet.Filters{AppID: a.ID, Group: "none"}, s.clock())
	if err != nil {
		return nil, err
	}
	accessories, err := accessoriesOf(ctx, q, a.Accessories, s.clock())
	if err != nil {
		return nil, err
	}
	ref := project.DefaultBranch
	if project.LastSyncedSha.Valid {
		ref = project.LastSyncedSha.String
	}
	out := AppDetail{
		Id: a.ID, Name: words.AppName(a.Service, a.Destination), Service: a.Service, Destination: a.Destination,
		Kind: a.Kind, ConfigPath: a.ConfigPath, Hostnames: nonNil(a.Hostnames),
		Project:      NamedRef{Id: a.ProjectID, Name: a.ProjectName},
		ConfigUrl:    s.Git.FileURL(a.RepoFullName, ref, a.ConfigPath, 0),
		Releases:     releases,
		Accessories:  accessories,
		Board:        s.board(b),
		Image:        nullString(a.Image),
		VersionPath:  nullString(a.VersionPath),
		SourceRepo:   nullString(a.SourceRepo),
		SecretNames:  nonNil(a.SecretNames),
		BuildOnPush:  a.BuildOnPush,
		DeployOnPush: a.DeployOnPush,
		// A roll back turned Deploy on push off, not a person.
		DeployPausedByRollback: a.DeployPausedAt.Valid && !a.DeployOnPush,
	}
	if out.Builds, err = s.buildsOf(ctx, q, a); err != nil {
		return nil, err
	}
	out.Roles = make([]AppRole, 0, len(a.Roles))
	for _, r := range a.Roles {
		out.Roles = append(out.Roles, AppRole{Hosts: len(r.Hosts), Name: r.Name})
	}
	if len(releases) > 0 {
		out.Release = &releases[0]
	}
	out.VersionFile = a.VersionPath.String
	if out.VersionFile == "" {
		out.VersionFile = gitsync.VersionPath(a.ConfigPath, a.Destination)
	}
	nodes := project.DeployMode == actions.NodesMode
	if out.CurrentDeploy, err = s.currentDeploy(ctx, q, a.ID, a.RepoFullName, nodes); err != nil {
		return nil, err
	}
	out.DeployMode = DeployMode(project.DeployMode)
	out.Units, out.Problems = []UnitStatus{}, []string{}
	if nodes {
		app := db.App{ID: a.ID, ProjectID: a.ProjectID, Service: a.Service, Destination: a.Destination}
		if out.Units, out.Problems, err = s.nodesStatus(ctx, q, app); err != nil {
			return nil, err
		}
		// Why Meridian can't build the app, such as an unreadable source repo.
		if a.BuildProblem.Valid {
			out.Problems = append(out.Problems, a.BuildProblem.String)
		}
	}
	// A tunnel's edge config runs no app: its page is the tunnel.
	if a.Kind == "accessories" {
		w, err := tunnels.Load(ctx, q, s.clock())
		if err != nil {
			return nil, err
		}
		if t := w.ForConfig(db.App{ID: a.ID, ProjectID: a.ProjectID}); t != nil {
			anchor := t.Anchor()
			out.TunnelAnchor = &anchor
		}
	}
	return GetApp200JSONResponse(out), nil
}

// accessoriesOf is each accessory, with an instance per host Git lists, and
// the server at that host: by hostname, else by name. It creates none.
func accessoriesOf(ctx context.Context, q *db.Queries, entries store.Accessories, now time.Time) ([]AccessoryInfo, error) {
	out := []AccessoryInfo{}
	if len(entries) == 0 {
		return out, nil
	}
	var hosts []string
	var services []sql.NullString
	for _, e := range entries {
		hosts = append(hosts, e.Hosts...)
		services = append(services, sql.NullString{String: e.Service, Valid: true})
	}
	servers, err := q.ListServersByHosts(ctx, db.ListServersByHostsParams{Hostnames: hosts, Names: hosts})
	if err != nil {
		return nil, fmt.Errorf("accessory servers: %w", err)
	}
	placements, err := q.ListAccessoryPlacements(ctx, services)
	if err != nil {
		return nil, fmt.Errorf("accessory placements: %w", err)
	}
	type key struct {
		server  int64
		service string
	}
	first := map[key]db.ListAccessoryPlacementsRow{}
	for _, p := range placements {
		k := key{p.ServerID, p.Service.String}
		if _, ok := first[k]; !ok {
			first[k] = p
		}
	}
	find := func(host string) *db.Server {
		for i := range servers {
			if servers[i].Hostname == host {
				return &servers[i]
			}
		}
		for i := range servers {
			if servers[i].Name == host {
				return &servers[i]
			}
		}
		return nil
	}
	for _, e := range entries {
		info := AccessoryInfo{Name: e.Name, Service: e.Service, Image: e.Image, Instances: []AccessoryInstance{}}
		for _, host := range e.Hosts {
			inst := AccessoryInstance{Host: host, State: Unknown}
			if srv := find(host); srv != nil {
				inst.ServerId = &srv.ID
				if srv.LastSeenAt.Valid && !ingest.Stale(*srv, now) {
					p, ok := first[key{srv.ID, e.Service}]
					switch {
					case !ok:
						inst.State = Missing
					case p.State.String == "running":
						inst.State = Running
					default:
						inst.State = Stopped
					}
				}
			}
			info.Instances = append(info.Instances, inst)
		}
		out = append(out, info)
	}
	return out, nil
}

// currentDeploy is the app's newest deploy, with each server's progress as
// its agent reports the new version running; nil when there is none. A nodes
// deploy never has a CI run, so it is never "Not started by CI".
func (s *server) currentDeploy(ctx context.Context, q *db.Queries, appID int64, repo string, nodes bool) (*DeployInfo, error) {
	rows, err := q.ListDeploysByApp(ctx, db.ListDeploysByAppParams{AppID: appID, Limit: 1})
	if err != nil {
		return nil, fmt.Errorf("list deploys: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	d := rows[0]
	unclaimed := !nodes && !d.CiRunID.Valid && d.CreatedAt.Time.Before(s.clock().Add(-fleet.UnclaimedAfter))
	label, tone := deployState(d, unclaimed)
	by := "Git"
	if d.ActorID.Valid {
		by = strings.TrimSpace(d.ActorName.String)
		if by == "" {
			by = d.ActorEmail.String
		}
	} else if nodes {
		// A build's deploy has no actor either: Activity says Meridian
		// made it, and so does the app's page.
		meridian, err := q.DeployedByMeridian(ctx, db.DeployedByMeridianParams{AppID: appID, CommitSha: d.CommitSha})
		if err != nil {
			return nil, fmt.Errorf("find who deployed: %w", err)
		}
		if meridian {
			by = "Meridian"
		}
	}
	out := &DeployInfo{
		Id: d.ID, Kind: d.Kind, Version: d.Version, CommitSha: d.CommitSha, CommitUrl: s.Git.CommitURL(repo, d.CommitSha),
		StateLabel: label, Tone: DeployInfoTone(tone), CiUrl: nullString(d.CiUrl), RequestedBy: by,
		CreatedAt: d.CreatedAt.Time.UTC(), Progress: []DeployProgress{},
	}
	servers, err := q.ListAppServers(ctx, appID)
	if err != nil {
		return nil, fmt.Errorf("list app servers: %w", err)
	}
	running, err := q.ListRunningVersionsOfApp(ctx, sql.NullInt64{Int64: appID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("list running versions: %w", err)
	}
	versions := map[int64][]string{}
	for _, r := range running {
		versions[r.ServerID] = append(versions[r.ServerID], r.Version.String)
	}
	for _, srv := range servers {
		v := nonNil(versions[srv.ID])
		out.Progress = append(out.Progress, DeployProgress{
			Done: slices.Contains(v, d.Version), Name: srv.Name, ServerId: srv.ID, ShortName: fleet.Server{Server: srv}.ShortName(), Versions: v,
		})
	}
	return out, nil
}

// deployState is Deploy#state_label and the tone the page gives it.
func deployState(d db.ListDeploysByAppRow, unclaimed bool) (string, string) {
	tone := "info"
	label := words.Humanize(d.Status)
	switch {
	case d.Status == "completed":
		label = words.Humanize(d.Conclusion.String)
		if label == "" {
			label = "Finished"
		}
		tone = "bad"
		if d.Conclusion.String == "success" {
			tone = "ok"
		}
	case unclaimed:
		label, tone = "Not started by CI", "warn"
	}
	return label, tone
}

// nodesStatus is, for an app of a nodes project, what each server it is
// assigned to last reported for its unit (waiting when nothing yet), and why
// some server can't run it now. It asks desired.For of each of those servers,
// which is fine for one operator's fleet; problems name secrets, never their
// values.
func (s *server) nodesStatus(ctx context.Context, q *db.Queries, app db.App) ([]UnitStatus, []string, error) {
	servers, err := q.ListAppServers(ctx, app.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("list app servers: %w", err)
	}
	key := nodeapi.Key(app.Service, app.Destination)
	reports, err := q.ListUnitReportsForApp(ctx, db.ListUnitReportsForAppParams{ProjectID: app.ProjectID, UnitKey: key})
	if err != nil {
		return nil, nil, fmt.Errorf("list unit reports: %w", err)
	}
	reported := map[int64]db.UnitReport{}
	for _, r := range reports {
		reported[r.ServerID] = r
	}
	units := make([]UnitStatus, 0, len(servers))
	for _, srv := range servers {
		u := UnitStatus{ServerId: srv.ID, Server: srv.Name, Status: UnitStatusStatusWaiting}
		if r, ok := reported[srv.ID]; ok {
			at := r.ReportedAt.Time.UTC()
			u.Status, u.Version, u.ReportedAt, u.Error = UnitStatusStatus(r.Status), &r.Version, &at, nullString(r.Error)
		}
		units = append(units, u)
	}

	if s.Vault == nil {
		return units, []string{noSecretsKey}, nil
	}
	problems := []string{}
	seen := map[string]bool{}
	add := func(text string) {
		if !seen[text] {
			seen[text] = true
			problems = append(problems, text)
		}
	}
	for _, srv := range servers {
		_, found, err := desired.For(ctx, q, s.Vault, srv.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range found {
			if p.AppID != app.ID {
				continue
			}
			for _, text := range problemTexts(p, srv.Name) {
				add(text)
			}
		}
	}
	return units, problems, nil
}

// problemTexts says why a server leaves the app out, as the app's page shows
// it: a missing secret by its name alone, so two servers missing it are one
// line.
func problemTexts(p desired.Problem, server string) []string {
	var out []string
	for _, name := range p.MissingSecrets {
		out = append(out, "Meridian has no value for "+name+".")
	}
	if p.ConfigError != "" {
		out = append(out, "The config doesn't load: "+p.ConfigError)
	}
	if p.NoMatchingHost {
		out = append(out, "The config's hosts: no longer name "+server+".")
	}
	if p.ConflictsWith != 0 {
		out = append(out, fmt.Sprintf("Another app runs as %s on %s, so this one can't.", p.Key, server))
	}
	if p.KeyTooLong {
		out = append(out, fmt.Sprintf("The app's name and destination are %d characters together; a server runs at most %d.", len(p.Key), nodeapi.MaxKeyBytes))
	}
	return out
}

// SetBuildSettings turns Build on push and Deploy on push on or off. Build
// on push belongs to the config: its destinations share one source repo and
// image, so it is set on every app row of the config. Deploy on push is this
// destination's own.
func (s *server) SetBuildSettings(ctx context.Context, req SetBuildSettingsRequestObject) (SetBuildSettingsResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	q := db.New(s.Store.ReadDB())
	app, err := q.GetApp(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return SetBuildSettings404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, fmt.Errorf("get app: %w", err)
	}
	project, err := q.GetProject(ctx, app.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	if project.DeployMode != actions.NodesMode {
		return SetBuildSettings422JSONResponse{Error: actions.BuildsNeedNodes}, nil
	}
	body := orZero(req.Body)
	if body.BuildOnPush != nil && *body.BuildOnPush {
		switch {
		case !app.SourceRepo.Valid:
			return SetBuildSettings422JSONResponse{Error: "Build on push needs the source repo Meridian builds from: add the meridian.source label to the config."}, nil
		case !app.Image.Valid:
			return SetBuildSettings422JSONResponse{Error: "Build on push needs the image Meridian pushes: add image to the config."}, nil
		}
	}
	if body.BuildOnPush == nil && body.DeployOnPush == nil {
		return SetBuildSettings204Response{}, nil
	}
	onOff := map[bool]string{true: "on", false: "off"}
	var changes []string
	details := store.Details{}
	if body.BuildOnPush != nil {
		changes = append(changes, "Build on push "+onOff[*body.BuildOnPush])
		details["build_on_push"] = *body.BuildOnPush
	}
	if body.DeployOnPush != nil {
		changes = append(changes, "Deploy on push "+onOff[*body.DeployOnPush])
		details["deploy_on_push"] = *body.DeployOnPush
	}
	details["summary"] = "Turned " + strings.Join(changes, " and ") + " for " + words.AppName(app.Service, app.Destination)
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if body.BuildOnPush != nil {
			if err := q.SetConfigBuildOnPush(ctx, db.SetConfigBuildOnPushParams{
				BuildOnPush: *body.BuildOnPush, ProjectID: app.ProjectID, ConfigPath: app.ConfigPath,
			}); err != nil {
				return fmt.Errorf("set build on push: %w", err)
			}
		}
		if body.DeployOnPush != nil {
			if err := q.SetAppDeployOnPush(ctx, db.SetAppDeployOnPushParams{DeployOnPush: *body.DeployOnPush, ID: app.ID}); err != nil {
				return fmt.Errorf("set deploy on push: %w", err)
			}
		}
		return events.Record(ctx, q, events.Event{
			Action: "app.build_settings", ActorID: u.ID, Subject: &events.Subject{Type: "App", ID: app.ID},
			Details: details, At: s.clock(),
		})
	})
	if err != nil {
		return nil, err
	}
	s.changed()
	return SetBuildSettings204Response{}, nil
}

// buildsOf is the newest builds of the app's image in its project.
func (s *server) buildsOf(ctx context.Context, q *db.Queries, app db.GetAppWithProjectRow) ([]BuildInfo, error) {
	out := []BuildInfo{}
	if !app.Image.Valid {
		return out, nil
	}
	rows, err := q.ListBuildsForApp(ctx, db.ListBuildsForAppParams{ProjectID: app.ProjectID, Image: app.Image.String, Limit: buildHistory})
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	for _, b := range rows {
		out = append(out, BuildInfo{
			Id: b.ID, CommitSha: b.CommitSha, Url: s.Git.CommitURL(b.SourceRepo, b.CommitSha), Tag: b.Tag, Status: BuildInfoStatus(b.Status), Error: nullString(b.Error),
			CreatedAt: b.CreatedAt.Time.UTC(), StartedAt: nullTime(b.StartedAt), FinishedAt: nullTime(b.FinishedAt),
		})
	}
	return out, nil
}
