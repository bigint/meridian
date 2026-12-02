package sync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// ipHost is a host that is an address, whose first part its neighbours share.
var ipHost = regexp.MustCompile(`\A[0-9.:]+\z`)

// ServerForHost is the server Git's host names: the one
// with that hostname, else that name, else the row an agent made before Git
// listed the host, else a new row named by the host. Git names servers by the
// host Kaji SSHes to; agents report the machine's own hostname. Either finds
// the same row.
func ServerForHost(ctx context.Context, q *db.Queries, host string, now time.Time) (int64, error) {
	return newServerFinder(q, now).forHost(ctx, host)
}

// serverFinder is ServerForHost for every host of one write transaction. It
// lists the servers agents made that no app is assigned to once, rather than
// scanning the table again for every new host. The list follows the
// transaction: a server taken over is renamed in it, one given an assignment
// leaves it, and after an assignment is deleted it is listed again when next
// needed.
type serverFinder struct {
	q      *db.Queries
	now    time.Time
	agents []db.Server // meaningful once listed
	listed bool
}

func newServerFinder(q *db.Queries, now time.Time) *serverFinder {
	return &serverFinder{q: q, now: now}
}

func (f *serverFinder) forHost(ctx context.Context, host string) (int64, error) {
	server, err := f.q.GetServerByHostname(ctx, host)
	if err == nil {
		return server.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("find server %q: %w", host, err)
	}
	if server, err = f.q.GetServerByName(ctx, host); err == nil {
		return server.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("find server %q: %w", host, err)
	}
	if id, ok, err := f.reportedAs(ctx, host); err != nil || ok {
		return id, err
	}
	id, err := f.q.CreateServer(ctx, db.CreateServerParams{
		Name: host, Hostname: host, CreatedAt: store.Time{Time: f.now}, UpdatedAt: store.Time{Time: f.now},
	})
	if err != nil {
		return 0, fmt.Errorf("create server %q: %w", host, err)
	}
	return id, nil
}

// assigned: the server has an assignment now, so it is no agent's to offer.
func (f *serverFinder) assigned(serverID int64) {
	f.agents = slices.DeleteFunc(f.agents, func(s db.Server) bool { return s.ID == serverID })
}

// unassigned: an assignment was deleted, which may have been its server's
// last.
func (f *serverFinder) unassigned() { f.listed = false }

// unassignedAgents is the servers an agent made that no app is assigned to.
func (f *serverFinder) unassignedAgents(ctx context.Context) ([]db.Server, error) {
	if !f.listed {
		agents, err := f.q.ListUnassignedAgentServers(ctx)
		if err != nil {
			return nil, fmt.Errorf("list agents' servers: %w", err)
		}
		f.agents, f.listed = agents, true
	}
	return f.agents, nil
}

// reportedAs takes over the row an agent made, named by the machine's
// hostname, when exactly one such row with no assignment shares the host's
// first DNS label. A row already named by another of Git's hosts is that
// host's, even before a sync writes its assignment (web-1.sgp and web-1.fra
// in one config).
func (f *serverFinder) reportedAs(ctx context.Context, host string) (int64, bool, error) {
	if ipHost.MatchString(host) {
		return 0, false, nil
	}
	label := firstLabel(host)
	candidates, err := f.unassignedAgents(ctx)
	if err != nil {
		return 0, false, err
	}
	var matches []db.Server
	for _, s := range candidates {
		if slices.ContainsFunc([]string{s.Hostname, s.Name}, func(name string) bool {
			return !ipHost.MatchString(name) && firstLabel(name) == label
		}) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return 0, false, nil
	}
	taken, err := gitHosts(ctx, f.q)
	if err != nil {
		return 0, false, err
	}
	matches = slices.DeleteFunc(matches, func(s db.Server) bool { return taken[s.Name] })
	if len(matches) != 1 {
		return 0, false, nil
	}
	id := matches[0].ID
	err = f.q.RenameServer(ctx, db.RenameServerParams{Name: host, Hostname: host, UpdatedAt: store.Time{Time: f.now}, ID: id})
	if err != nil {
		return 0, false, fmt.Errorf("rename server %d to %q: %w", id, host, err)
	}
	for i := range f.agents {
		if f.agents[i].ID == id {
			f.agents[i].Name, f.agents[i].Hostname = host, host
		}
	}
	return id, true, nil
}

// gitHosts is every host any app's config lists, for its roles or its
// accessories. appconfig.AllNodes names no one server, so it is left out.
func gitHosts(ctx context.Context, q *db.Queries) (map[string]bool, error) {
	rows, err := q.ListAppHosts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps' hosts: %w", err)
	}
	hosts := map[string]bool{}
	for _, row := range rows {
		for _, role := range row.Roles {
			for _, h := range role.Hosts {
				hosts[h] = true
			}
		}
		for _, accessory := range row.Accessories {
			for _, h := range accessory.Hosts {
				hosts[h] = true
			}
		}
	}
	delete(hosts, appconfig.AllNodes)
	return hosts, nil
}

// firstLabel is a name's first DNS label: web-1 for web-1.example.com.
func firstLabel(name string) string {
	label, _, _ := strings.Cut(name, ".")
	return label
}
