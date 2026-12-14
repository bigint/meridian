// Package fleet is the board of which services run where, and the map of where the servers are.
package fleet

// One read transaction and a fixed set of queries, so the cells agree however large the fleet.

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// Labels are the labels the board filters by.
var Labels = []string{"region", "provider", "role"}

// readError is a board query that failed.
type readError struct {
	What   string
	Source error
}

func (e *readError) Error() string {
	return "board: read " + e.What + ": " + e.Source.Error()
}

func (e *readError) Unwrap() error {
	return e.Source
}

func read(what string, err error) error {
	return &readError{What: what, Source: err}
}

// App is a service on the board.
type App struct {
	ID      uuid.UUID
	Service string
}

// Host is a server on the board.
type Host struct {
	Server    servers.Server
	Reporting bool
	Stale     bool
}

// NewHost judges the server as of now.
func NewHost(server servers.Server, now time.Time) Host {
	return Host{
		Reporting: server.LastSeenAt != nil,
		Stale:     presence.Stale(server, now),
		Server:    server,
	}
}

func (h Host) ID() uuid.UUID {
	return h.Server.ID
}

func (h Host) Name() string {
	return h.Server.Name
}

// Region is the region code, or "" until one is set.
func (h Host) Region() string {
	if h.Server.Region == nil {
		return ""
	}
	return *h.Server.Region
}

func (h Host) label(key string) string {
	return h.Server.Labels[key]
}

// Cell is a service on a server.
type Cell struct {
	AppID    uuid.UUID
	ServerID uuid.UUID
	State    State
	// What the server reported, never the deployment's version standing in for it.
	Versions []string
}

// Filters narrow the board; a zero field keeps all.
type Filters struct {
	Project  *uuid.UUID
	Labels   map[string]string
	ServerID *uuid.UUID
}

// Board is the services, the servers and the cells where they meet.
type Board struct {
	Apps    map[uuid.UUID]App
	Servers map[uuid.UUID]Host
	Tagged  map[uuid.UUID]bool
	All     []Cell
}

// LoadBoard reads the board the filters keep.
func LoadBoard(ctx context.Context, db store.DB, p *presence.Presence, targets *placement.Targets, filters Filters, now time.Time) (Board, error) {
	every, err := alive(ctx, db, p)
	if err != nil {
		return Board{}, err
	}
	hosts := filtered(every, filters, now)
	apps, assigned, err := loadApps(ctx, db, targets, filters, hosts)
	if err != nil {
		return Board{}, err
	}
	tagged, err := loadTagged(ctx, db, apps)
	if err != nil {
		return Board{}, err
	}
	running, err := loadRunning(ctx, db, apps, hosts)
	if err != nil {
		return Board{}, err
	}

	board := Board{
		Apps:    apps,
		Servers: hosts,
		Tagged:  tagged,
	}
	pairs := map[[2]uuid.UUID]bool{}
	for pair := range assigned {
		pairs[pair] = true
	}
	for pair := range running {
		pairs[pair] = true
	}
	sorted := slices.SortedFunc(maps.Keys(pairs), func(a, b [2]uuid.UUID) int {
		return cmp.Or(placement.CompareUUID(a[0], b[0]), placement.CompareUUID(a[1], b[1]))
	})
	for _, pair := range sorted {
		if cell, ok := board.cell(pair, assigned[pair], running[pair]); ok {
			board.All = append(board.All, cell)
		}
	}
	slices.SortStableFunc(board.All, func(a, b Cell) int {
		return cmp.Or(
			strings.Compare(apps[a.AppID].Service, apps[b.AppID].Service),
			strings.Compare(hosts[a.ServerID].Name(), hosts[b.ServerID].Name()),
			placement.CompareUUID(a.AppID, b.AppID),
			placement.CompareUUID(a.ServerID, b.ServerID),
		)
	})
	return board, nil
}

func (b Board) cell(pair [2]uuid.UUID, assigned bool, containers []string) (Cell, bool) {
	appID, serverID := pair[0], pair[1]
	host, ok := b.Servers[serverID]
	if !ok {
		return Cell{}, false
	}
	var versions []string
	for _, version := range containers {
		versions = pushUnique(versions, version)
	}
	state, ok := decide(assigned, versions, b.Tagged[appID], host)
	if !ok {
		return Cell{}, false
	}
	return Cell{
		AppID:    appID,
		ServerID: serverID,
		State:    state,
		Versions: versions,
	}, true
}

func loadApps(ctx context.Context, db store.DB, targets *placement.Targets, filters Filters, hosts map[uuid.UUID]Host) (map[uuid.UUID]App, map[[2]uuid.UUID]bool, error) {
	rows, err := db.Query(ctx, "SELECT id, project_id, name FROM services")
	if err != nil {
		return nil, nil, read("services", err)
	}
	defer rows.Close()
	apps := map[uuid.UUID]App{}
	for rows.Next() {
		var id, projectID uuid.UUID
		var name string
		if err := rows.Scan(&id, &projectID, &name); err != nil {
			return nil, nil, read("services", err)
		}
		if filters.Project != nil && *filters.Project != projectID {
			continue
		}
		apps[id] = App{ID: id, Service: name}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, read("services", err)
	}
	assigned := map[[2]uuid.UUID]bool{}
	for _, pair := range targets.Pairs() {
		_, app := apps[pair[0]]
		_, host := hosts[pair[1]]
		if app && host {
			assigned[pair] = true
		}
	}
	return apps, assigned, nil
}

func loadTagged(ctx context.Context, db store.DB, apps map[uuid.UUID]App) (map[uuid.UUID]bool, error) {
	rows, err := db.Query(ctx,
		`SELECT DISTINCT ON (d.service_id) d.service_id, d.image FROM deployments d
         WHERE d.status = 'active' ORDER BY d.service_id, d.id DESC`,
	)
	if err != nil {
		return nil, read("releases", err)
	}
	defer rows.Close()
	tagged := map[uuid.UUID]bool{}
	for rows.Next() {
		var serviceID uuid.UUID
		var image string
		if err := rows.Scan(&serviceID, &image); err != nil {
			return nil, read("releases", err)
		}
		if _, ok := apps[serviceID]; ok && hasTag(image) {
			tagged[serviceID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, read("releases", err)
	}
	return tagged, nil
}

func loadRunning(ctx context.Context, db store.DB, apps map[uuid.UUID]App, hosts map[uuid.UUID]Host) (map[[2]uuid.UUID][]string, error) {
	rows, err := db.Query(ctx,
		`SELECT service_id, server_id, version
           FROM placements WHERE state = 'running' AND service_id IS NOT NULL
           ORDER BY id`,
	)
	if err != nil {
		return nil, read("placements", err)
	}
	defer rows.Close()
	running := map[[2]uuid.UUID][]string{}
	for rows.Next() {
		var serviceID, serverID uuid.UUID
		var version *string
		if err := rows.Scan(&serviceID, &serverID, &version); err != nil {
			return nil, read("placements", err)
		}
		_, app := apps[serviceID]
		_, host := hosts[serverID]
		if !app || !host {
			continue
		}
		pair := [2]uuid.UUID{serviceID, serverID}
		text := ""
		if version != nil {
			text = *version
		}
		running[pair] = append(running[pair], text)
	}
	if err := rows.Err(); err != nil {
		return nil, read("placements", err)
	}
	return running, nil
}

// Hosts is the servers the filters keep, and every value of each filter label.
func Hosts(ctx context.Context, db store.DB, p *presence.Presence, filters Filters, now time.Time) (map[uuid.UUID]Host, map[string][]string, error) {
	every, err := alive(ctx, db, p)
	if err != nil {
		return nil, nil, err
	}
	return filtered(every, filters, now), labelValues(every), nil
}

func alive(ctx context.Context, db store.DB, p *presence.Presence) ([]servers.Server, error) {
	every, err := servers.AliveIn(ctx, db, nil)
	if err != nil {
		return nil, read("servers", err)
	}
	p.OverlayAll(every)
	return every, nil
}

func filtered(every []servers.Server, filters Filters, now time.Time) map[uuid.UUID]Host {
	out := map[uuid.UUID]Host{}
	for _, s := range every {
		if filters.ServerID != nil && *filters.ServerID != s.ID {
			continue
		}
		kept := true
		for key, value := range filters.Labels {
			if value == "" {
				continue
			}
			if have, ok := filterValue(s, key); !ok || have != value {
				kept = false
				break
			}
		}
		if kept {
			out[s.ID] = NewHost(s, now)
		}
	}
	return out
}

// filterValue is a server's value for a filter: its region is the column, not an agent label.
func filterValue(server servers.Server, key string) (string, bool) {
	if key == "region" {
		if server.Region == nil {
			return "", false
		}
		return *server.Region, true
	}
	value, ok := server.Labels[key]
	return value, ok
}

func labelValues(every []servers.Server) map[string][]string {
	out := map[string][]string{}
	for _, key := range Labels {
		values := map[string]bool{}
		for _, s := range every {
			if value, ok := filterValue(s, key); ok && value != "" {
				values[value] = true
			}
		}
		out[key] = slices.Sorted(maps.Keys(values))
		if out[key] == nil {
			out[key] = []string{}
		}
	}
	return out
}

func hasTag(image string) bool {
	name, _, _ := strings.Cut(image, "@")
	at := strings.LastIndexByte(name, ':')
	if at < 0 {
		return false
	}
	tag := name[at+1:]
	return tag != "" && !strings.Contains(tag, "/")
}

func pushUnique(list []string, value string) []string {
	if slices.Contains(list, value) {
		return list
	}
	return append(list, value)
}
