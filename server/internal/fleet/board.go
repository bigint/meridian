// Package fleet compares what Git says should run with what agents report:
// drift, computed on read and never stored, and the board built from it. It
// is a port of the Rails Drift module and Board model. The board loads every
// cell with the same fixed set of queries however large the fleet, then
// filters, groups and pages in memory.
package fleet

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
)

// The drift states, in the order the strip shows them.
const (
	InSync  = "in_sync"
	Drifted = "drifted"
	Missing = "missing"
	Stray   = "stray"
	Stale   = "stale"
	Unknown = "unknown"
)

var (
	// States are every drift state.
	States = []string{InSync, Drifted, Missing, Stray, Stale, Unknown}
	// Attention are the states that need a person, most urgent first.
	Attention = []string{Missing, Drifted, Stray, Stale}
	severity  = []string{Missing, Drifted, Stray, Stale, Unknown, InSync}
	// health, worst first: a cell shows the worst among its containers.
	health = []string{"unhealthy", "starting", "healthy"}
	// Labels are the server labels the board filters and groups by.
	Labels = []string{"region", "provider", "role"}
)

const (
	PerPage        = 25
	AutoGroupAbove = 30
	// UnclaimedAfter is how long a deploy no CI run has claimed still counts as going out.
	UnclaimedAfter = 15 * time.Minute
)

// State decides one role's cell state, in the order Drift.state did.
// assigned: Git places the app here; versions: what runs; release: the newest
// release version, "" when there is none to compare with.
func State(assigned bool, versions []string, release string, reporting, stale bool) string {
	switch {
	case !reporting:
		if assigned {
			return Unknown
		}
		return ""
	case stale:
		return Stale
	case !assigned:
		if len(versions) == 0 {
			return ""
		}
		return Stray
	case len(versions) == 0:
		return Missing
	case release == "":
		return Unknown
	}
	for _, v := range versions {
		if v != release {
			return Drifted
		}
	}
	return InSync
}

// Worst is the state that needs attention first among several.
func Worst(states []string) string {
	best := ""
	rank := len(severity)
	for _, s := range states {
		if i := slices.Index(severity, s); i >= 0 && i < rank {
			best, rank = s, i
		}
	}
	return best
}

func attentionRank(state string) int {
	if i := slices.Index(Attention, state); i >= 0 {
		return i
	}
	return len(Attention)
}

// App is an app as the board shows it.
type App struct {
	ID           int64
	ProjectID    int64
	ProjectName  string
	RepoFullName string
	Service      string
	Destination  string
	Kind         string
	ConfigPath   string
	Versioned    bool
	SourceRepo   string
	Hostnames    []string
}

// Name is "web · production", or "web".
func (a App) Name() string { return gitsync.AppName(a.Service, a.Destination) }

// Server is a server as the board shows it.
type Server struct {
	db.Server
	Reporting bool
	Stale     bool
}

// Label returns one of the server's labels, or "".
func (s Server) Label(key string) string { return s.Labels[key] }

// ShortName is "web-1" for "web-1.example.com"; IPs stay whole.
func (s Server) ShortName() string {
	if ingest.IsIP(s.Name) {
		return s.Name
	}
	return strings.SplitN(s.Name, ".", 2)[0]
}

// Cell is one app on one server. State is the worst of RoleStates: each role
// Git assigns here, and each role running here that Git doesn't, has its own.
type Cell struct {
	App        *App
	Server     *Server
	State      string
	Versions   []string // what the server reported running, never Git's version standing in for it
	Health     string
	Release    string
	RoleStates map[string]string
}

// Version is the first version running.
func (c Cell) Version() string {
	for _, v := range c.Versions {
		if v != "" {
			return v
		}
	}
	return ""
}

// AttentionItem is something a person should look at.
type AttentionItem struct {
	State   string // missing, drifted, stray, stale, or unsynced
	App     *App
	Server  *Server
	Count   int
	Cell    *Cell
	Project *Project
}

// Project is a project as the board needs it.
type Project struct {
	ID       int64
	Name     string
	Unsynced bool
}

// Release is an app's newest release.
type Release struct{ Version, CommitSha string }

// Filters are what the board, the map and the pages narrow it by.
type Filters struct {
	Project  int64
	AppQuery string // part of a service or destination
	Service  string
	State    string
	Group    string // a label, "none", or "" for automatic
	View     string // "apps" or "servers"
	Page     int
	Labels   map[string]string // region, provider, role
	AppID    int64
	ServerID int64
}

// Group is one block of the grid: the servers with one value of the label
// the board groups by.
type Group struct {
	Name    string
	Rows    []int64 // app ids in the apps view, server ids in the servers view
	Columns []int64
	Cells   []*Cell
}

// Board is the apps × servers grid and everything around it.
type Board struct {
	Filters   Filters
	Apps      map[int64]*App
	Servers   map[int64]*Server
	Releases  map[int64]Release
	Projects  []Project
	Deploying map[int64]bool // apps with a deploy going out

	all []*Cell
}

// Load reads the board in a fixed number of queries.
func Load(ctx context.Context, q *db.Queries, f Filters, now time.Time) (*Board, error) {
	b := &Board{Filters: f, Apps: map[int64]*App{}, Servers: map[int64]*Server{}, Releases: map[int64]Release{}, Deploying: map[int64]bool{}}

	servers, err := q.ListServersOrdered(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: servers: %w", err)
	}
	for _, s := range servers {
		if f.ServerID != 0 && s.ID != f.ServerID {
			continue
		}
		match := true
		for key, value := range f.Labels {
			if value != "" && s.Labels[key] != value {
				match = false
			}
		}
		if !match {
			continue
		}
		srv := &Server{Server: s, Reporting: s.LastSeenAt.Valid, Stale: ingest.Stale(s, now)}
		b.Servers[s.ID] = srv
	}

	apps, err := q.ListDeployableAppsWithProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: apps: %w", err)
	}
	query := strings.ToLower(f.AppQuery)
	for _, a := range apps {
		if (f.AppID != 0 && a.ID != f.AppID) || (f.Project != 0 && a.ProjectID != f.Project) || (f.Service != "" && a.Service != f.Service) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(a.Service), query) && !strings.Contains(strings.ToLower(a.Destination), query) {
			continue
		}
		b.Apps[a.ID] = &App{
			ID: a.ID, ProjectID: a.ProjectID, ProjectName: a.ProjectName, RepoFullName: a.RepoFullName,
			Service: a.Service, Destination: a.Destination, Kind: a.Kind, ConfigPath: a.ConfigPath,
			Versioned: a.VersionPath.Valid && a.VersionPath.String != "", SourceRepo: a.SourceRepo.String, Hostnames: a.Hostnames,
		}
	}

	releases, err := q.ListLatestReleases(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: releases: %w", err)
	}
	for _, r := range releases {
		if app, ok := b.Apps[r.AppID]; ok && app.Versioned {
			b.Releases[r.AppID] = Release{Version: r.Version, CommitSha: r.CommitSha}
		}
	}

	projects, err := q.ListProjectsForBoard(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: projects: %w", err)
	}
	for _, p := range projects {
		b.Projects = append(b.Projects, Project{ID: p.ID, Name: p.Name, Unsynced: gitsync.Unsynced(p.CheckedAt, p.CreatedAt, now)})
	}

	deploys, err := q.CountActiveDeploysByApp(ctx, store.Time{Time: now.Add(-UnclaimedAfter)})
	if err != nil {
		return nil, fmt.Errorf("board: deploys: %w", err)
	}
	for _, d := range deploys {
		if d.N > 0 {
			b.Deploying[d.AppID] = true
		}
	}

	type pair struct{ app, server int64 }
	assigned := map[pair][]string{}
	assignments, err := q.ListAllAssignments(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: assignments: %w", err)
	}
	for _, a := range assignments {
		if b.Apps[a.AppID] != nil && b.Servers[a.ServerID] != nil {
			k := pair{a.AppID, a.ServerID}
			assigned[k] = append(assigned[k], a.Role)
		}
	}
	type container struct{ role, version, health string }
	running := map[pair][]container{}
	placements, err := q.ListRunningAppPlacements(ctx)
	if err != nil {
		return nil, fmt.Errorf("board: placements: %w", err)
	}
	for _, p := range placements {
		if b.Apps[p.AppID.Int64] != nil && b.Servers[p.ServerID] != nil {
			k := pair{p.AppID.Int64, p.ServerID}
			running[k] = append(running[k], container{p.Role.String, p.Version.String, p.Health.String})
		}
	}

	keys := map[pair]bool{}
	var order []pair
	for k := range assigned {
		keys[k] = true
		order = append(order, k)
	}
	for k := range running {
		if !keys[k] {
			order = append(order, k)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].app != order[j].app {
			return order[i].app < order[j].app
		}
		return order[i].server < order[j].server
	})

	for _, k := range order {
		app, server := b.Apps[k.app], b.Servers[k.server]
		wanted := assigned[k]
		byRole := map[string][]string{}
		var roles []string
		for _, r := range wanted {
			if !slices.Contains(roles, r) {
				roles = append(roles, r)
			}
		}
		var versions []string
		healthIndex := len(health)
		cellHealth := ""
		for _, c := range running[k] {
			if _, ok := byRole[c.role]; !ok && !slices.Contains(roles, c.role) {
				roles = append(roles, c.role)
			}
			byRole[c.role] = appendUnique(byRole[c.role], c.version)
			versions = appendUnique(versions, c.version)
			if c.health != "" {
				i := slices.Index(health, c.health)
				if i < 0 {
					i = len(health)
				}
				if cellHealth == "" || i < healthIndex {
					cellHealth, healthIndex = c.health, i
				}
			}
		}
		release := b.Releases[k.app].Version
		roleStates := map[string]string{}
		var states []string
		for _, role := range roles {
			st := State(slices.Contains(wanted, role), byRole[role], release, server.Reporting, server.Stale)
			if st != "" {
				roleStates[role] = st
				states = append(states, st)
			}
		}
		state := Worst(states)
		if state == "" {
			continue
		}
		b.all = append(b.all, &Cell{App: app, Server: server, State: state, Versions: versions, Health: cellHealth, Release: release, RoleStates: roleStates})
	}
	return b, nil
}

func appendUnique(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// All is every cell, ignoring the state filter.
func (b *Board) All() []*Cell { return b.all }

// View is "apps" or "servers".
func (b *Board) View() string {
	if b.Filters.View == "servers" {
		return "servers"
	}
	return "apps"
}

// StateFilter is the state filter when it names a state.
func (b *Board) StateFilter() string {
	if slices.Contains(States, b.Filters.State) {
		return b.Filters.State
	}
	return ""
}

// Summary counts cells per state, ignoring the state filter.
func (b *Board) Summary() map[string]int {
	out := map[string]int{}
	for _, c := range b.all {
		out[c.State]++
	}
	return out
}

// Cells are the cells after the state filter.
func (b *Board) Cells() []*Cell {
	state := b.StateFilter()
	if state == "" {
		return b.all
	}
	var out []*Cell
	for _, c := range b.all {
		if c.State == state {
			out = append(out, c)
		}
	}
	return out
}

// GroupBy is the label the grid is grouped by, or "".
func (b *Board) GroupBy() string {
	switch {
	case b.Filters.Group == "none":
		return ""
	case slices.Contains(Labels, b.Filters.Group):
		return b.Filters.Group
	}
	regions := map[string]bool{}
	for _, s := range b.Servers {
		if r := s.Label("region"); r != "" {
			regions[r] = true
		}
	}
	if len(b.Servers) > AutoGroupAbove || len(regions) > 1 {
		return "region"
	}
	return ""
}

// Attention lists what needs a person, in the order they should look at it.
// A silent agent is one item for its server; more than three silent servers
// are one item for all of them. Unsynced projects come first.
func (b *Board) Attention() []AttentionItem {
	var items []AttentionItem
	quiet := map[int64][]*Cell{}
	var quietOrder []int64
	for _, c := range b.all {
		switch c.State {
		case Missing, Drifted, Stray:
			items = append(items, AttentionItem{State: c.State, App: c.App, Server: c.Server, Count: 1, Cell: c})
		case Stale:
			if _, ok := quiet[c.Server.ID]; !ok {
				quietOrder = append(quietOrder, c.Server.ID)
			}
			quiet[c.Server.ID] = append(quiet[c.Server.ID], c)
		}
	}
	if len(quiet) > 3 {
		items = append(items, AttentionItem{State: Stale, Count: len(quiet)})
	} else {
		for _, id := range quietOrder {
			cells := quiet[id]
			items = append(items, AttentionItem{State: Stale, Server: cells[0].Server, Count: len(cells), Cell: cells[0]})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, c := items[i], items[j]
		if ra, rc := attentionRank(a.State), attentionRank(c.State); ra != rc {
			return ra < rc
		}
		an, cn := "", ""
		if a.App != nil {
			an = a.App.Name()
		}
		if c.App != nil {
			cn = c.App.Name()
		}
		if an != cn {
			return an < cn
		}
		as, cs := "", ""
		if a.Server != nil {
			as = a.Server.Name
		}
		if c.Server != nil {
			cs = c.Server.Name
		}
		return as < cs
	})

	var out []AttentionItem
	for i := range b.Projects {
		p := &b.Projects[i]
		if p.Unsynced && (b.Filters.Project == 0 || p.ID == b.Filters.Project) {
			out = append(out, AttentionItem{State: "unsynced", Project: p, Count: 1})
		}
	}
	return append(out, items...)
}

// Rows are the grid's rows: apps by name, or servers by group then name.
func (b *Board) Rows() []int64 {
	seen := map[int64]bool{}
	var rows []int64
	group := b.GroupBy()
	for _, c := range b.Cells() {
		id := c.App.ID
		if b.View() == "servers" {
			id = c.Server.ID
		}
		if !seen[id] {
			seen[id] = true
			rows = append(rows, id)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if b.View() == "apps" {
			return b.Apps[rows[i]].Name() < b.Apps[rows[j]].Name()
		}
		si, sj := b.Servers[rows[i]], b.Servers[rows[j]]
		gi, gj := "", ""
		if group != "" {
			gi, gj = si.Label(group), sj.Label(group)
		}
		if gi != gj {
			return gi < gj
		}
		return si.Name < sj.Name
	})
	return rows
}

// Pages is how many pages the rows fill, at least one.
func (b *Board) Pages() int {
	return max(int(math.Ceil(float64(len(b.Rows()))/PerPage)), 1)
}

// Page is the page asked for, kept within range.
func (b *Board) Page() int {
	return min(max(b.Filters.Page, 1), b.Pages())
}

// PageRows are the rows on this page.
func (b *Board) PageRows() []int64 {
	rows := b.Rows()
	start := (b.Page() - 1) * PerPage
	if start >= len(rows) {
		return nil
	}
	return rows[start:min(start+PerPage, len(rows))]
}

// Groups are the page's cells, grouped by the board's label.
func (b *Board) Groups() []Group {
	visible := map[int64]bool{}
	pageRows := b.PageRows()
	for _, id := range pageRows {
		visible[id] = true
	}
	group := b.GroupBy()
	byName := map[string][]*Cell{}
	var names []string
	for _, c := range b.Cells() {
		row := c.App.ID
		if b.View() == "servers" {
			row = c.Server.ID
		}
		if !visible[row] {
			continue
		}
		name := ""
		if group != "" {
			name = c.Server.Label(group)
		}
		if _, ok := byName[name]; !ok {
			names = append(names, name)
		}
		byName[name] = append(byName[name], c)
	}
	sort.Strings(names)

	var out []Group
	for _, name := range names {
		cells := byName[name]
		inGroup := map[int64]bool{}
		columnSet := map[int64]bool{}
		var columns []int64
		for _, c := range cells {
			row, col := c.App.ID, c.Server.ID
			if b.View() == "servers" {
				row, col = c.Server.ID, c.App.ID
			}
			inGroup[row] = true
			if !columnSet[col] {
				columnSet[col] = true
				columns = append(columns, col)
			}
		}
		sort.Slice(columns, func(i, j int) bool { return b.nameOfColumn(columns[i]) < b.nameOfColumn(columns[j]) })
		var rows []int64
		for _, id := range pageRows {
			if inGroup[id] {
				rows = append(rows, id)
			}
		}
		out = append(out, Group{Name: name, Rows: rows, Columns: columns, Cells: cells})
	}
	return out
}

func (b *Board) nameOfColumn(id int64) string {
	if b.View() == "apps" {
		return b.Servers[id].Name
	}
	return b.Apps[id].Name()
}

// LabelValues are the values each filter label takes across the fleet.
func LabelValues(ctx context.Context, q *db.Queries) (map[string][]string, error) {
	servers, err := q.ListServersOrdered(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, key := range Labels {
		seen := map[string]bool{}
		values := []string{}
		for _, s := range servers {
			if v := s.Labels[key]; v != "" && !seen[v] {
				seen[v] = true
				values = append(values, v)
			}
		}
		sort.Strings(values)
		out[key] = values
	}
	return out, nil
}
