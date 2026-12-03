package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

func (s *server) ListServers(ctx context.Context, req ListServersRequestObject) (ListServersResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	servers, err := q.ListServersOrdered(ctx)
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
		if silent && srv.LastSeenAt.Valid && !ingest.Stale(srv, now) {
			continue
		}
		out.Servers = append(out.Servers, serverSummary(srv, now))
	}
	if err := counted(ctx, q, now, out.Servers); err != nil {
		return nil, err
	}
	return ListServers200JSONResponse(out), nil
}

// counted fills in each summary's running and stray counts. The stray
// counts come from one board of the whole fleet, built only when there is
// a summary to fill.
func counted(ctx context.Context, q *db.Queries, now time.Time, sums []ServerSummary) error {
	if len(sums) == 0 {
		return nil
	}
	counts, err := q.CountRunningPerServer(ctx)
	if err != nil {
		return fmt.Errorf("count running: %w", err)
	}
	running := map[int64]int{}
	for _, c := range counts {
		running[c.ServerID] = int(c.Running)
	}
	b, err := fleet.Load(ctx, q, fleet.Filters{Group: "none"}, now)
	if err != nil {
		return err
	}
	stray := strayCounts(b)
	for i := range sums {
		sums[i].Running, sums[i].Stray = running[sums[i].Id], stray[sums[i].Id]
	}
	return nil
}

func serverSummary(srv db.Server, now time.Time) ServerSummary {
	fs := fleet.Server{Server: srv}
	out := ServerSummary{
		Id: srv.ID, Name: srv.Name, ShortName: fs.ShortName(), Hostname: srv.Hostname, Labels: labels(srv.Labels),
		AgentVersion: nullString(srv.AgentVersion), LastSeenAt: nullTime(srv.LastSeenAt),
		Reporting: srv.LastSeenAt.Valid, Stale: ingest.Stale(srv, now), Roles: rolesOf(srv),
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
	services, err := q.ListAllServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	for _, sv := range services {
		names[sv.ID] = sv.Name
	}
	placements := make([]PlacementInfo, 0, len(rows))
	running := 0
	for _, p := range rows {
		if p.State.String == "running" {
			running++
		}
		info := PlacementInfo{
			Id: p.ID, Name: p.Name, Kind: p.Kind, ContainerId: p.ContainerID, DeploymentId: nullInt(p.DeploymentID),
			Service: nullString(p.Service), Role: nullString(p.Role), Image: nullString(p.Image),
			Version: nullString(p.Version), State: nullString(p.State), Health: nullString(p.Health),
			StartedAt: nullTime(p.StartedAt),
		}
		if name, ok := names[p.ServiceID.Int64]; ok && p.ServiceID.Valid {
			info.App = &NamedRef{Id: p.ServiceID.Int64, Name: name}
		}
		placements = append(placements, info)
	}
	sum := serverSummary(srv, now)
	return GetServer200JSONResponse(ServerDetail{
		Id: sum.Id, Name: sum.Name, ShortName: sum.ShortName, Hostname: sum.Hostname, Labels: sum.Labels,
		Latitude: sum.Latitude, Longitude: sum.Longitude, AgentVersion: sum.AgentVersion,
		IntervalSeconds: sum.IntervalSeconds, LastSeenAt: sum.LastSeenAt, Reporting: sum.Reporting, Stale: sum.Stale,
		Placements: placements, Board: s.board(b), Running: running, Stray: strayCounts(b)[srv.ID],
		Roles: sum.Roles, PublicIp: nullString(srv.PublicIp), MeshAddress: meshAddress(srv),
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

// strayCounts is how many stray cells each server has on b.
func strayCounts(b *fleet.Board) map[int64]int {
	out := map[int64]int{}
	for _, c := range b.Cells() {
		if c.State == fleet.Stray {
			out[c.Server.ID]++
		}
	}
	return out
}

// rolesOf is a server's roles, never nil.
func rolesOf(srv db.Server) []string {
	if srv.Roles == nil {
		return []string{}
	}
	return srv.Roles
}

// meshAddress is the server's address on the mesh, 10.210.<n/256>.<n%256>.
func meshAddress(srv db.Server) *string {
	if !srv.MeshIndex.Valid {
		return nil
	}
	a := join.Address(srv.MeshIndex.Int64)
	return &a
}
