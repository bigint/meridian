package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/tunnels"
)

const (
	// releaseHistory is how many releases an app's page lists.
	releaseHistory = 20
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
		Project:     NamedRef{Id: a.ProjectID, Name: a.ProjectName},
		ConfigUrl:   s.Git.FileURL(a.RepoFullName, ref, a.ConfigPath, 0),
		Releases:    releases,
		Accessories: accessories,
		Board:       s.board(b),
		Image:       nullString(a.Image),
		VersionPath: nullString(a.VersionPath),
		SourceRepo:  nullString(a.SourceRepo),
		SecretNames: nonNil(a.SecretNames),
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
	if out.CurrentDeploy, err = s.currentDeploy(ctx, q, a.ID, a.RepoFullName); err != nil {
		return nil, err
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
// its agent reports the new version running; nil when there is none.
func (s *server) currentDeploy(ctx context.Context, q *db.Queries, appID int64, repo string) (*DeployInfo, error) {
	rows, err := q.ListDeploysByApp(ctx, db.ListDeploysByAppParams{AppID: appID, Limit: 1})
	if err != nil {
		return nil, fmt.Errorf("list deploys: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	d := rows[0]
	unclaimed := !d.CiRunID.Valid && d.CreatedAt.Time.Before(s.clock().Add(-fleet.UnclaimedAfter))
	label, tone := deployState(d, unclaimed)
	by := "Git"
	if d.ActorID.Valid {
		by = strings.TrimSpace(d.ActorName.String)
		if by == "" {
			by = d.ActorEmail.String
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
