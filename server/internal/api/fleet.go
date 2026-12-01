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

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/templates"
	"github.com/bigint/meridian/server/internal/tunnels"
)

const (
	// releaseHistory is how many releases an app's page lists.
	releaseHistory = 20
	// eventsPerPage is the activity page's size.
	eventsPerPage = 50
	// jumpLimit is how many matches the search menu shows.
	jumpLimit = 8
	// maxQuery is the longest search kept.
	maxQuery = 100
)

var commitish = regexp.MustCompile(`\A[0-9a-fA-F]{7,40}\z`)

func (s *server) GetBoard(ctx context.Context, req GetBoardRequestObject) (GetBoardResponseObject, error) {
	p := req.Params
	f := fleet.Filters{
		Project:  orZero(p.Project),
		AppQuery: strings.TrimSpace(orZero(p.App)),
		State:    orZero(p.State),
		Group:    orZero(p.Group),
		View:     orZero(p.View),
		Page:     orZero(p.Page),
		Labels:   map[string]string{"region": orZero(p.Region), "provider": orZero(p.Provider), "role": orZero(p.Role)},
	}
	q := db.New(s.Store.ReadDB())
	b, err := fleet.Load(ctx, q, f, s.clock())
	if err != nil {
		return nil, err
	}
	values, err := fleet.LabelValues(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("label values: %w", err)
	}
	board := s.board(b)
	rows, err := q.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	projects := make([]BoardProject, 0, len(rows))
	for _, pr := range rows {
		projects = append(projects, BoardProject{Id: pr.ID, Name: pr.Name, RepoFullName: pr.RepoFullName, SyncError: nullString(pr.SyncError), CheckedAt: nullTime(pr.CheckedAt)})
	}
	started, err := q.GettingStarted(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting started: %w", err)
	}
	filters := StringMap{}
	set := func(k, v string) {
		if v != "" {
			filters[k] = v
		}
	}
	if f.Project != 0 {
		filters["project"] = fmt.Sprint(f.Project)
	}
	set("app", f.AppQuery)
	set("state", b.StateFilter())
	set("group", f.Group)
	set("view", f.View)
	for _, l := range fleet.Labels {
		set(l, f.Labels[l])
	}
	page := BoardPage{
		Apps: board.Apps, Attention: board.Attention, GroupBy: board.GroupBy, Groups: board.Groups,
		Page: board.Page, Pages: board.Pages, Rows: board.Rows, Servers: board.Servers, State: board.State,
		Summary: board.Summary, View: BoardPageView(board.View),
		Projects: projects, LabelValues: values, Filters: filters,
	}
	page.GettingStarted.Projects, page.GettingStarted.Reports, page.GettingStarted.Deploys = started.HasProjects, started.HasReports, started.HasDeploys
	return GetBoard200JSONResponse(page), nil
}

// board is the JSON of a loaded board: the page's groups, and only the apps
// and servers they or the attention list name.
func (s *server) board(b *fleet.Board) Board {
	out := Board{
		View:      BoardView(b.View()),
		Page:      b.Page(),
		Pages:     b.Pages(),
		Rows:      len(b.Rows()),
		Summary:   map[string]int{},
		Attention: []AttentionItem{},
		Groups:    []BoardGroup{},
		Apps:      []BoardApp{},
		Servers:   []BoardServer{},
	}
	if g := b.GroupBy(); g != "" {
		out.GroupBy = &g
	}
	if st := b.StateFilter(); st != "" {
		out.State = &st
	}
	for _, st := range fleet.States {
		out.Summary[st] = 0
	}
	for st, n := range b.Summary() {
		out.Summary[st] = n
	}
	apps, servers := map[int64]bool{}, map[int64]bool{}
	for _, it := range b.Attention() {
		item := AttentionItem{State: it.State, Count: it.Count}
		if it.App != nil {
			item.AppId = &it.App.ID
			apps[it.App.ID] = true
		}
		if it.Server != nil {
			item.ServerId = &it.Server.ID
			servers[it.Server.ID] = true
		}
		if it.Project != nil {
			item.ProjectId = &it.Project.ID
		}
		out.Attention = append(out.Attention, item)
	}
	for _, g := range b.Groups() {
		group := BoardGroup{Name: g.Name, Rows: g.Rows, Columns: g.Columns, Cells: make([]BoardCell, 0, len(g.Cells))}
		for _, c := range g.Cells {
			apps[c.App.ID], servers[c.Server.ID] = true, true
			cell := BoardCell{
				AppId: c.App.ID, ServerId: c.Server.ID, State: c.State,
				Versions: nonNil(c.Versions), RoleStates: StringMap(c.RoleStates),
				Health: optional(c.Health), Release: optional(c.Release), Version: optional(c.Version()),
			}
			group.Cells = append(group.Cells, cell)
		}
		out.Groups = append(out.Groups, group)
	}
	for id := range apps {
		a := b.Apps[id]
		ba := BoardApp{
			Id: a.ID, Name: a.Name(), Service: a.Service, Destination: a.Destination,
			ProjectId: a.ProjectID, ProjectName: a.ProjectName, Deploying: b.Deploying[a.ID],
		}
		if r, ok := b.Releases[a.ID]; ok {
			ba.Release = &r.Version
			u := s.versionURL(a.RepoFullName, a.SourceRepo, r.Version, r.CommitSha)
			ba.ReleaseUrl = &u
		}
		out.Apps = append(out.Apps, ba)
	}
	slices.SortFunc(out.Apps, func(x, y BoardApp) int { return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.Id, y.Id)) })
	for id := range servers {
		out.Servers = append(out.Servers, boardServer(b.Servers[id]))
	}
	slices.SortFunc(out.Servers, func(x, y BoardServer) int { return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.Id, y.Id)) })
	return out
}

func boardServer(s *fleet.Server) BoardServer {
	return BoardServer{
		Id: s.ID, Name: s.Name, ShortName: s.ShortName(), Hostname: s.Hostname,
		Labels: labels(s.Labels), Reporting: s.Reporting, Stale: s.Stale, LastSeenAt: nullTime(s.LastSeenAt),
	}
}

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
			Id: a.ID, Name: gitsync.AppName(a.Service, a.Destination), Service: a.Service, Destination: a.Destination,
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
		Id: a.ID, Name: gitsync.AppName(a.Service, a.Destination), Service: a.Service, Destination: a.Destination,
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
	type role = struct {
		Hosts int    `json:"hosts"`
		Name  string `json:"name"`
	}
	out.Roles = make([]role, 0, len(a.Roles))
	for _, r := range a.Roles {
		out.Roles = append(out.Roles, role{Hosts: len(r.Hosts), Name: r.Name})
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

// accessoriesOf is Accessory.for: each accessory, with an instance per host
// Git lists, found on the servers the way Server.for_host finds them.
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
	servers, err := q.ListServersByHosts(ctx, hosts)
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

func (s *server) ListServers(ctx context.Context, req ListServersRequestObject) (ListServersResponseObject, error) {
	servers, err := db.New(s.Store.ReadDB()).ListServersOrdered(ctx)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	now := s.clock()
	query := strings.ToLower(trimQuery(orZero(req.Params.Q)))
	silent := orZero(req.Params.Silent)
	out := ServerList{Servers: []ServerSummary{}}
	for _, srv := range servers {
		if query != "" && !strings.Contains(strings.ToLower(srv.Name), query) && !strings.Contains(strings.ToLower(srv.Hostname), query) {
			continue
		}
		if silent && !ingest.Stale(srv, now) {
			continue
		}
		out.Servers = append(out.Servers, serverSummary(srv, now))
	}
	return ListServers200JSONResponse(out), nil
}

func serverSummary(srv db.Server, now time.Time) ServerSummary {
	fs := fleet.Server{Server: srv}
	out := ServerSummary{
		Id: srv.ID, Name: srv.Name, ShortName: fs.ShortName(), Hostname: srv.Hostname, Labels: labels(srv.Labels),
		AgentVersion: nullString(srv.AgentVersion), LastSeenAt: nullTime(srv.LastSeenAt),
		Reporting: srv.LastSeenAt.Valid, Stale: ingest.Stale(srv, now),
	}
	if srv.Latitude.Valid {
		out.Latitude = &srv.Latitude.Float64
	}
	if srv.Longitude.Valid {
		out.Longitude = &srv.Longitude.Float64
	}
	if srv.IntervalSeconds.Valid {
		n := int(srv.IntervalSeconds.Int64)
		out.IntervalSeconds = &n
	}
	return out
}

func (s *server) GetServer(ctx context.Context, req GetServerRequestObject) (GetServerResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	srv, err := q.GetServer(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetServer404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get server: %w", err)
	}
	now := s.clock()
	rows, err := q.ListCurrentPlacementsByServer(ctx, srv.ID)
	if err != nil {
		return nil, fmt.Errorf("list placements: %w", err)
	}
	b, err := fleet.Load(ctx, q, fleet.Filters{ServerID: srv.ID, Group: "none"}, now)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	apps, err := q.ListDeployableAppsWithProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	for _, a := range apps {
		names[a.ID] = gitsync.AppName(a.Service, a.Destination)
	}
	placements := make([]PlacementInfo, 0, len(rows))
	for _, p := range rows {
		info := PlacementInfo{
			Id: p.ID, Name: p.Name, Kind: p.Kind, Destination: p.Destination, ContainerId: p.ContainerID,
			Service: nullString(p.Service), Role: nullString(p.Role), Image: nullString(p.Image),
			Version: nullString(p.Version), State: nullString(p.State), Health: nullString(p.Health),
			StartedAt: nullTime(p.StartedAt),
		}
		if name, ok := names[p.AppID.Int64]; ok && p.AppID.Valid {
			info.App = &NamedRef{Id: p.AppID.Int64, Name: name}
		}
		placements = append(placements, info)
	}
	sum := serverSummary(srv, now)
	return GetServer200JSONResponse(ServerDetail{
		Id: sum.Id, Name: sum.Name, ShortName: sum.ShortName, Hostname: sum.Hostname, Labels: sum.Labels,
		Latitude: sum.Latitude, Longitude: sum.Longitude, AgentVersion: sum.AgentVersion,
		IntervalSeconds: sum.IntervalSeconds, LastSeenAt: sum.LastSeenAt, Reporting: sum.Reporting, Stale: sum.Stale,
		Placements: placements, Board: s.board(b),
	}), nil
}

func (s *server) UpdateServerLocation(ctx context.Context, req UpdateServerLocationRequestObject) (UpdateServerLocationResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("locate server: no user in the context")
	}
	in := orZero(req.Body)
	if errs := requireKeys(nullable("latitude", in.Latitude), nullable("longitude", in.Longitude)); len(errs) > 0 {
		return UpdateServerLocation422JSONResponse{Errors: errs}, nil
	}
	errs := map[string][]string{}
	if in.Latitude.Value != nil && (*in.Latitude.Value < -90 || *in.Latitude.Value > 90) {
		errs["latitude"] = []string{"must be in -90..90"}
	}
	if in.Longitude.Value != nil && (*in.Longitude.Value < -180 || *in.Longitude.Value > 180) {
		errs["longitude"] = []string{"must be in -180..180"}
	}
	if len(errs) > 0 {
		return UpdateServerLocation422JSONResponse{Errors: errs}, nil
	}
	now := s.clock()
	arg := db.UpdateServerLocationParams{ID: req.Id, UpdatedAt: store.Time{Time: now}}
	if in.Latitude.Value != nil {
		arg.Latitude = sql.NullFloat64{Float64: *in.Latitude.Value, Valid: true}
	}
	if in.Longitude.Value != nil {
		arg.Longitude = sql.NullFloat64{Float64: *in.Longitude.Value, Valid: true}
	}
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		srv, err := q.GetServer(ctx, req.Id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		} else if err != nil {
			return fmt.Errorf("get server: %w", err)
		}
		if err := q.UpdateServerLocation(ctx, arg); err != nil {
			return fmt.Errorf("locate server: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action: "server.located", ActorID: user.ID, Subject: &events.Subject{Type: "Server", ID: srv.ID},
			Details: store.Details{"summary": "Placed " + srv.Name + " on the map"}, At: now,
		})
	})
	if errors.Is(err, errNotFound) {
		return UpdateServerLocation404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	s.changed()
	return UpdateServerLocation204Response{}, nil
}

func (s *server) ListEvents(ctx context.Context, req ListEventsRequestObject) (ListEventsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	pattern := ""
	if action := orZero(req.Params.Action); action != "" {
		pattern = escapeLike(action) + "%"
	}
	// Past the last page, however far, is the last page. The first page
	// needs no count.
	page := max(orZero(req.Params.Page), 1)
	if page > 1 {
		n, err := q.CountEvents(ctx, pattern)
		if err != nil {
			return nil, fmt.Errorf("count events: %w", err)
		}
		page = min(page, max(int((n+eventsPerPage-1)/eventsPerPage), 1))
	}
	rows, err := q.ListEventsPage(ctx, db.ListEventsPageParams{Pattern: pattern, Lim: eventsPerPage + 1, Off: int64(page-1) * eventsPerPage})
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	out := EventPage{Events: []EventInfo{}, Page: page, More: len(rows) > eventsPerPage}
	for _, r := range rows[:min(len(rows), eventsPerPage)] {
		out.Events = append(out.Events, EventInfo{
			Id: r.ID, Action: r.Action, Summary: eventSummary(r.Action, r.Details), ActorName: actorName(r),
			SubjectType: nullString(r.SubjectType), SubjectId: nullInt(r.SubjectID), CreatedAt: r.CreatedAt.Time.UTC(),
			Commit: detail(r.Details, "commit"), PullRequest: detail(r.Details, "pull_request"), CiUrl: detail(r.Details, "ci_url"),
		})
	}
	return ListEvents200JSONResponse(out), nil
}

// detail is one of an event's string details, or nil.
func detail(d store.Details, key string) *string {
	if v, ok := d[key].(string); ok && v != "" {
		return &v
	}
	return nil
}

// actorName is who asked for it: a person, or where it came from (a deploy
// from Git says Git), or else Meridian itself.
func actorName(r db.ListEventsPageRow) string {
	if strings.TrimSpace(r.ActorName.String) != "" {
		return r.ActorName.String
	}
	if r.ActorEmail.Valid {
		return r.ActorEmail.String
	}
	if by, ok := r.Details["by"].(string); ok && by != "" {
		return by
	}
	return "Meridian"
}

// eventSummary is the event's own summary, or its action humanized as
// Rails did: "project.created" reads "Project.created".
func eventSummary(action string, details store.Details) string {
	if s, ok := details["summary"].(string); ok && s != "" {
		return s
	}
	h := strings.ReplaceAll(strings.TrimSuffix(action, "_id"), "_", " ")
	if h == "" {
		return h
	}
	return strings.ToUpper(h[:1]) + h[1:]
}

func (s *server) Jump(ctx context.Context, req JumpRequestObject) (JumpResponseObject, error) {
	query := trimQuery(orZero(req.Params.Q))
	out := JumpResults{Results: []JumpResult{}}
	if query == "" {
		return Jump200JSONResponse(out), nil
	}
	q := db.New(s.Store.ReadDB())
	pattern, prefix := "%"+escapeLike(query)+"%", escapeLike(query)+"%"
	apps, err := q.JumpApps(ctx, db.JumpAppsParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump apps: %w", err)
	}
	servers, err := q.JumpServers(ctx, db.JumpServersParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump servers: %w", err)
	}
	projects, err := q.JumpProjects(ctx, db.JumpProjectsParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump projects: %w", err)
	}
	for _, a := range apps {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindApp, Id: a.ID, Name: gitsync.AppName(a.Service, a.Destination)})
	}
	for _, srv := range servers {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindServer, Id: srv.ID, Name: srv.Name})
	}
	for _, p := range projects {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindProject, Id: p.ID, Name: p.Name})
	}
	lower := strings.ToLower(query)
	rank := func(name string) int {
		if strings.HasPrefix(strings.ToLower(name), lower) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out.Results, func(x, y JumpResult) int {
		return cmp.Or(cmp.Compare(rank(x.Name), rank(y.Name)), cmp.Compare(len(x.Name), len(y.Name)), cmp.Compare(x.Name, y.Name))
	})
	out.Results = out.Results[:min(len(out.Results), jumpLimit)]
	return Jump200JSONResponse(out), nil
}

func (s *server) ListAgentTokens(ctx context.Context, _ ListAgentTokensRequestObject) (ListAgentTokensResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	tokens, err := q.ListAgentTokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	servers, err := q.ListServersOrdered(ctx)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	now := s.clock()
	version := s.Config.Version
	if version == "dev" {
		version = "latest"
	}
	meridianURL := ""
	if s.Config.URL != nil {
		meridianURL = strings.TrimSuffix(s.Config.URL.String(), "/")
	}
	out := AgentTokenList{
		Tokens: []AgentTokenInfo{}, Silent: []ServerSummary{}, Never: []ServerSummary{},
		Install: templates.Render("kamal/agent-accessories.yml", map[string]string{"meridian_url": meridianURL, "agent_version": version}),
	}
	for _, t := range tokens {
		info := AgentTokenInfo{
			Id: t.ID, Label: t.Label, Fleet: t.Fleet, CreatedAt: t.CreatedAt.Time.UTC(),
			LastUsedAt: nullTime(t.LastUsedAt), RevokedAt: nullTime(t.RevokedAt),
		}
		if t.ServerID.Valid {
			info.Server = &NamedRef{Id: t.ServerID.Int64, Name: t.ServerName.String}
		}
		out.Tokens = append(out.Tokens, info)
	}
	for _, srv := range servers {
		switch {
		case !srv.LastSeenAt.Valid:
			out.Never = append(out.Never, serverSummary(srv, now))
		case ingest.Stale(srv, now):
			out.Silent = append(out.Silent, serverSummary(srv, now))
		}
	}
	return ListAgentTokens200JSONResponse(out), nil
}

func (s *server) CreateAgentToken(ctx context.Context, req CreateAgentTokenRequestObject) (CreateAgentTokenResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("create token: no user in the context")
	}
	in := orZero(req.Body)
	if errs := requireKeys(required("label", in.Label), required("fleet", in.Fleet)); len(errs) > 0 {
		return CreateAgentToken422JSONResponse{Errors: errs}, nil
	}
	label := strings.TrimSpace(in.Label.orZero())
	if label == "" {
		return CreateAgentToken422JSONResponse{Errors: map[string][]string{"label": {"can't be blank"}}}, nil
	}
	now := s.clock()
	var row db.AgentToken
	var token string
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var err error
		if row, token, err = agents.Create(ctx, q, label, in.Fleet.orZero(), now); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{
			Action: "agent_token.created", ActorID: user.ID, Subject: &events.Subject{Type: "AgentToken", ID: row.ID},
			Details: store.Details{"summary": "Created agent token “" + label + "”"}, At: now,
		})
	})
	if err != nil {
		return nil, err
	}
	return CreateAgentToken201JSONResponse{Id: row.ID, Token: token}, nil
}

func (s *server) RevokeAgentToken(ctx context.Context, req RevokeAgentTokenRequestObject) (RevokeAgentTokenResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("revoke token: no user in the context")
	}
	now := s.clock()
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		row, revoked, err := agents.Revoke(ctx, q, req.Id, now)
		if errors.Is(err, agents.ErrNotFound) {
			return errNotFound
		} else if err != nil {
			return err
		}
		if !revoked {
			return nil // already revoked: nothing new to record
		}
		return events.Record(ctx, q, events.Event{
			Action: "agent_token.revoked", ActorID: user.ID, Subject: &events.Subject{Type: "AgentToken", ID: row.ID},
			Details: store.Details{"summary": "Revoked agent token “" + row.Label + "”"}, At: now,
		})
	})
	if errors.Is(err, errNotFound) {
		return RevokeAgentToken404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	// Its open lines close at once, rather than at the next recheck.
	if s.Live != nil {
		s.Live.DisconnectToken(req.Id)
	}
	return RevokeAgentToken204Response{}, nil
}

// escapeLike escapes LIKE's wildcards with the "!" the queries name as ESCAPE.
func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// trimQuery is a search as typed: trimmed, and its first maxQuery characters.
func trimQuery(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxQuery {
		return string(r[:maxQuery])
	}
	return s
}

func labels(m store.StringMap) StringMap {
	out := StringMap{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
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
		CreatedAt: d.CreatedAt.Time.UTC(), Progress: []struct {
			Done      bool     `json:"done"`
			Name      string   `json:"name"`
			ServerId  int64    `json:"server_id"`
			ShortName string   `json:"short_name"`
			Versions  []string `json:"versions"`
		}{},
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
		out.Progress = append(out.Progress, struct {
			Done      bool     `json:"done"`
			Name      string   `json:"name"`
			ServerId  int64    `json:"server_id"`
			ShortName string   `json:"short_name"`
			Versions  []string `json:"versions"`
		}{slices.Contains(v, d.Version), srv.Name, srv.ID, fleet.Server{Server: srv}.ShortName(), v})
	}
	return out, nil
}
