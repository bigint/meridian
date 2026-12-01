package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/store/db"
)

func (s *server) GetMap(ctx context.Context, req GetMapRequestObject) (GetMapResponseObject, error) {
	p := req.Params
	f := fleet.Filters{
		Project:  orZero(p.Project),
		AppQuery: strings.TrimSpace(orZero(p.App)),
		Service:  orZero(p.Service),
		Group:    "none",
		Labels:   map[string]string{"region": orZero(p.Region), "provider": orZero(p.Provider), "role": orZero(p.Role)},
	}
	q := db.New(s.Store.ReadDB())
	now := s.clock()
	b, err := fleet.Load(ctx, q, f, now)
	if err != nil {
		return nil, err
	}
	m := fleet.NewWorldMap(b)
	out := WorldMap{
		Width: fleet.MapWidth, Height: fleet.MapHeight,
		Sites: []MapSite{}, Links: []MapPath{}, Flows: []MapPath{}, Apps: []BoardApp{}, Servers: []BoardServer{},
		Unlocated: []string{}, Projects: []NamedRef{}, Filters: StringMap{},
	}

	var hub *[2]float64
	hubName := "Meridian"
	acct, err := q.GetAccount(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("get account: %w", err)
	}
	if err == nil && acct.Latitude.Valid && acct.Longitude.Valid {
		x, y := fleet.MapPoint(acct.Latitude.Float64, acct.Longitude.Float64)
		hub = &[2]float64{x, y}
		if n := strings.TrimSpace(acct.LocationName.String); n != "" {
			hubName = n
		}
	}
	labels, hubLabel := m.Labels(hub, hubName)
	if hub != nil {
		out.Hub = &struct {
			Label *MapLabel `json:"label"`
			Name  string    `json:"name"`
			X     float64   `json:"x"`
			Y     float64   `json:"y"`
		}{Name: hubName, X: hub[0], Y: hub[1], Label: mapLabel(hubLabel)}
	}

	apps, servers := map[int64]bool{}, map[int64]bool{}
	for _, site := range m.Places() {
		ms := MapSite{
			Key: site.Key, X: site.X, Y: site.Y, Radius: site.Radius(), Name: site.Name(), State: site.State(),
			Stale: site.Stale(), Deploying: site.Deploying, ServersCount: len(site.Servers), Href: placePath(site),
			Cells: []BoardCell{},
		}
		var regions []string
		for _, srv := range site.Servers {
			servers[srv.ID] = true
			if r := srv.Label("region"); r != "" && !slices.Contains(regions, r) {
				regions = append(regions, r)
			}
		}
		ms.Regions = strings.Join(regions, ", ")
		if l, ok := labels[site.Key]; ok {
			ms.Label = mapLabel(&l)
		}
		cells := slices.Clone(site.Cells)
		slices.SortFunc(cells, func(a, c *fleet.Cell) int {
			return cmp.Or(cmp.Compare(a.App.Name(), c.App.Name()), cmp.Compare(a.Server.Name, c.Server.Name))
		})
		for _, c := range cells {
			apps[c.App.ID] = true
			ms.Cells = append(ms.Cells, BoardCell{
				AppId: c.App.ID, ServerId: c.Server.ID, State: c.State, Versions: nonNil(c.Versions),
				RoleStates: StringMap(c.RoleStates), Health: optional(c.Health), Release: optional(c.Release), Version: optional(c.Version()),
			})
		}
		out.Sites = append(out.Sites, ms)

		if hub != nil {
			live := !site.Stale()
			title := site.Name() + ": agent reports " + map[bool]string{true: "arriving", false: "have stopped"}[live]
			out.Flows = append(out.Flows, MapPath{D: fleet.Arc(site.X, site.Y, hub[0], hub[1], -0.12), Kind: "report", Live: live, Title: title})
		}
	}
	if hub != nil {
		for _, site := range m.Sites {
			if site.Deploying {
				out.Flows = append(out.Flows, MapPath{D: fleet.Arc(hub[0], hub[1], site.X, site.Y, -0.12), Kind: "deploy", Live: true, Title: "Deploying to " + site.Name()})
			}
		}
	}
	for _, l := range m.Links {
		names := make([]string, 0, len(l.Apps))
		for _, a := range l.Apps {
			names = append(names, a.Name())
		}
		out.Links = append(out.Links, MapPath{
			D:      fleet.Arc(l.From.X, l.From.Y, l.To.X, l.To.Y, 0.22),
			Weight: float64(int((1.4+float64(min(len(l.Apps), 8))*0.6)*100+0.5)) / 100,
			Title:  l.From.Name() + " ↔ " + l.To.Name() + ": " + sentence(names),
			Kind:   "link",
		})
	}
	for _, srv := range m.Unlocated {
		out.Unlocated = append(out.Unlocated, srv.ShortName())
	}

	board := s.board(b)
	for _, a := range board.Apps {
		if apps[a.Id] {
			out.Apps = append(out.Apps, a)
		}
	}
	for id := range servers {
		out.Servers = append(out.Servers, boardServer(b.Servers[id]))
	}
	for id := range apps {
		if !slices.ContainsFunc(out.Apps, func(a BoardApp) bool { return a.Id == id }) {
			a := b.Apps[id]
			out.Apps = append(out.Apps, BoardApp{Id: a.ID, Name: a.Name(), Service: a.Service, Destination: a.Destination, ProjectId: a.ProjectID, ProjectName: a.ProjectName})
		}
	}

	all, err := q.ListDeployableAppsWithProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	counts := map[string]int{}
	for _, a := range all {
		counts[a.Service]++
	}
	for service, n := range counts {
		out.Services = append(out.Services, struct {
			Count   int    `json:"count"`
			Service string `json:"service"`
		}{n, service})
	}
	slices.SortFunc(out.Services, func(a, c struct {
		Count   int    `json:"count"`
		Service string `json:"service"`
	}) int {
		return cmp.Compare(a.Service, c.Service)
	})
	if out.Services == nil {
		out.Services = make([]struct {
			Count   int    `json:"count"`
			Service string `json:"service"`
		}, 0)
	}

	for _, pr := range b.Projects {
		out.Projects = append(out.Projects, NamedRef{Id: pr.ID, Name: pr.Name})
	}
	if out.LabelValues, err = fleet.LabelValues(ctx, q); err != nil {
		return nil, fmt.Errorf("label values: %w", err)
	}
	set := func(k, v string) {
		if v != "" {
			out.Filters[k] = v
		}
	}
	if f.Project != 0 {
		out.Filters["project"] = fmt.Sprint(f.Project)
	}
	set("app", f.AppQuery)
	set("service", f.Service)
	for _, l := range fleet.Labels {
		set(l, f.Labels[l])
	}
	return GetMap200JSONResponse(out), nil
}

// placePath: a site's one server, else the board for its region.
func placePath(site *fleet.Site) string {
	if len(site.Servers) == 1 {
		return fmt.Sprintf("/servers/%d", site.Servers[0].ID)
	}
	if r := site.LabelValue("region"); r != "" {
		return "/board?region=" + url.QueryEscape(r)
	}
	return "/board"
}

func mapLabel(l *fleet.MapLabel) *MapLabel {
	if l == nil {
		return nil
	}
	out := &MapLabel{Text: l.Text, X: l.X, Y: l.Y, Anchor: l.Anchor}
	if l.Leader != nil {
		leader := slices.Clone(l.Leader)
		out.Leader = &leader
	}
	return out
}

// sentence joins names as Rails' to_sentence: "a", "a and b", "a, b and c".
func sentence(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
