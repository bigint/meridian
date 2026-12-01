package api

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/store/db"
)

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
	page.GettingStarted = GettingStarted{Projects: started.HasProjects, Reports: started.HasReports, Deploys: started.HasDeploys}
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
