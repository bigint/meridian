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

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// ipHost is a host that is an address, whose first part its neighbours share.
var ipHost = regexp.MustCompile(`\A[0-9.:]+\z`)

// ServerForHost is the server Git's host names (Server.for_host): the one
// with that hostname, else that name, else the row an agent made before Git
// listed the host, else a new row named by the host. Git names servers by the
// host Kamal SSHes to; agents report the machine's own hostname. Either finds
// the same row.
func ServerForHost(ctx context.Context, q *db.Queries, host string, now time.Time) (int64, error) {
	server, err := q.GetServerByHostname(ctx, host)
	if err == nil {
		return server.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("find server %q: %w", host, err)
	}
	if server, err = q.GetServerByName(ctx, host); err == nil {
		return server.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("find server %q: %w", host, err)
	}
	if id, ok, err := reportedAs(ctx, q, host, now); err != nil || ok {
		return id, err
	}
	id, err := q.CreateServer(ctx, db.CreateServerParams{
		Name: host, Hostname: host, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
	})
	if err != nil {
		return 0, fmt.Errorf("create server %q: %w", host, err)
	}
	return id, nil
}

// reportedAs takes over the row an agent made, named by the machine's
// hostname, when exactly one such row with no assignment shares the host's
// first DNS label. A row already named by another of Git's hosts is that
// host's, even before a sync writes its assignment (web-1.sgp and web-1.fra
// in one config).
func reportedAs(ctx context.Context, q *db.Queries, host string, now time.Time) (int64, bool, error) {
	if ipHost.MatchString(host) {
		return 0, false, nil
	}
	label := firstLabel(host)
	candidates, err := q.ListUnassignedAgentServers(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("list agents' servers: %w", err)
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
	taken, err := gitHosts(ctx, q)
	if err != nil {
		return 0, false, err
	}
	matches = slices.DeleteFunc(matches, func(s db.Server) bool { return taken[s.Name] })
	if len(matches) != 1 {
		return 0, false, nil
	}
	err = q.RenameServer(ctx, db.RenameServerParams{Name: host, Hostname: host, UpdatedAt: store.Time{Time: now}, ID: matches[0].ID})
	if err != nil {
		return 0, false, fmt.Errorf("rename server %d to %q: %w", matches[0].ID, host, err)
	}
	return matches[0].ID, true, nil
}

// gitHosts is every host any app's config lists, for its roles or its
// accessories.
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
	return hosts, nil
}

// firstLabel is a name's first DNS label: web-1 for web-1.example.com.
func firstLabel(name string) string {
	label, _, _ := strings.Cut(name, ".")
	return label
}
