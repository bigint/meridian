package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/buildkey"
	"github.com/bigint/meridian/server/internal/builds"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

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
		names[a.ID] = words.AppName(a.Service, a.Destination)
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
	// The runner says on every queued build that the key changed; only the
	// build server, with a pinned key, can be the one whose key it means.
	keyChanged := false
	if srv.Role == roleBuild && srv.SshHostKey.Valid {
		keyChanged, err = q.QueuedBuildsWaitWith(ctx, sql.NullString{String: builds.HostKeyChanged, Valid: true})
		if err != nil {
			return nil, fmt.Errorf("read waiting builds: %w", err)
		}
	}
	sum := serverSummary(srv, now)
	return GetServer200JSONResponse(ServerDetail{
		Id: sum.Id, Name: sum.Name, ShortName: sum.ShortName, Hostname: sum.Hostname, Labels: sum.Labels,
		Latitude: sum.Latitude, Longitude: sum.Longitude, AgentVersion: sum.AgentVersion,
		IntervalSeconds: sum.IntervalSeconds, LastSeenAt: sum.LastSeenAt, Reporting: sum.Reporting, Stale: sum.Stale,
		Placements: placements, Board: s.board(b),
		Role: srv.Role, SshAddress: nullString(srv.SshAddress), SshUser: nullString(srv.SshUser),
		SshPort: sshPort(srv.SshPort), SshHostKeyPinned: srv.SshHostKey.Valid, SshHostKeyChanged: keyChanged,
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

// The roles a server may have: none, a node Kaji deploys to, or the one
// server that builds images.
const (
	roleNone  = ""
	roleNode  = "node"
	roleBuild = "build"
)

// fieldsErr carries a form's field errors out of a write transaction.
type fieldsErr struct{ errs map[string][]string }

func (e *fieldsErr) Error() string { return "the form has problems" }

func (s *server) SetServerRole(ctx context.Context, req SetServerRoleRequestObject) (SetServerRoleResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	in := orZero(req.Body)
	role := strings.TrimSpace(in.Role)
	address := strings.TrimSpace(orZero(in.SshAddress))
	sshUser := strings.TrimSpace(orZero(in.SshUser))
	errs := map[string][]string{}
	switch role {
	case roleNone, roleNode, roleBuild:
	default:
		errs["role"] = []string{"must be none, node or build"}
	}
	if role == roleBuild && address == "" {
		errs["ssh_address"] = []string{"is required to build"}
	}
	if in.SshPort != nil && (*in.SshPort < 1 || *in.SshPort > 65535) {
		errs["ssh_port"] = []string{"must be in 1..65535"}
	}
	if len(errs) > 0 {
		return SetServerRole422JSONResponse{Errors: errs}, nil
	}

	now := s.clock()
	var wasRole string
	var nodesProjects []int64
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		srv, err := q.GetServer(ctx, req.Id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		} else if err != nil {
			return fmt.Errorf("get server: %w", err)
		}
		wasRole = srv.Role
		arg := db.SetServerRoleParams{ID: srv.ID, Role: role, UpdatedAt: store.Time{Time: now}}
		if role == roleBuild {
			other, err := q.GetBuildServer(ctx)
			if err == nil && other.ID != srv.ID {
				return &fieldsErr{map[string][]string{"role": {"another server already builds: " + other.Name}}}
			} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("get build server: %w", err)
			}
			arg.SshAddress = sql.NullString{String: address, Valid: true}
			arg.SshUser = sql.NullString{String: sshUser, Valid: sshUser != ""}
			if in.SshPort != nil {
				arg.SshPort = sql.NullInt64{Int64: int64(*in.SshPort), Valid: true}
			}
			// A pinned host key is the key of one address and port: it
			// stays only while the build server is reached where it was.
			if srv.Role == roleBuild && srv.SshAddress == arg.SshAddress && srv.SshPort == arg.SshPort {
				arg.SshHostKey = srv.SshHostKey
			}
		}
		if err := q.SetServerRole(ctx, arg); err != nil {
			return fmt.Errorf("set server role: %w", err)
		}
		if (wasRole == roleNode) != (role == roleNode) {
			if nodesProjects, err = q.ListNodesProjectIDs(ctx); err != nil {
				return fmt.Errorf("list nodes projects: %w", err)
			}
		}
		return events.Record(ctx, q, events.Event{
			Action: "server.role", ActorID: user.ID, Subject: &events.Subject{Type: "Server", ID: srv.ID},
			Details: store.Details{"summary": roleSummary(srv.Name, role), "role": role, "was": wasRole}, At: now,
		})
	})
	var invalid *fieldsErr
	switch {
	case errors.Is(err, errNotFound):
		return SetServerRole404JSONResponse{Error: "Not found."}, nil
	case errors.As(err, &invalid):
		return SetServerRole422JSONResponse{Errors: invalid.errs}, nil
	case err != nil:
		return nil, err
	}
	// Which servers are nodes decides where a nodes project's "*" hosts
	// run, so each of them syncs again, forced: its head has not moved.
	if s.Syncs != nil {
		for _, id := range nodesProjects {
			s.Syncs.SyncLater(id, true)
		}
	}
	s.changed()
	return SetServerRole204Response{}, nil
}

func roleSummary(name, role string) string {
	if role == roleNone {
		return "Took the role off " + name
	}
	return "Gave " + name + " the " + role + " role"
}

func (s *server) AcceptServerHostKey(ctx context.Context, req AcceptServerHostKeyRequestObject) (AcceptServerHostKeyResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		srv, err := q.GetServer(ctx, req.Id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		} else if err != nil {
			return fmt.Errorf("get server: %w", err)
		}
		if err := q.ClearServerHostKey(ctx, db.ClearServerHostKeyParams{ID: srv.ID, UpdatedAt: store.Time{Time: now}}); err != nil {
			return fmt.Errorf("clear host key: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action: "server.host_key_accepted", ActorID: user.ID, Subject: &events.Subject{Type: "Server", ID: srv.ID},
			Details: store.Details{"summary": "Accepted a new host key for " + srv.Name}, At: now,
		})
	})
	if errors.Is(err, errNotFound) {
		return AcceptServerHostKey404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	s.changed()
	return AcceptServerHostKey204Response{}, nil
}

func (s *server) GetBuildKey(ctx context.Context, req GetBuildKeyRequestObject) (GetBuildKeyResponseObject, error) {
	public, _, err := buildkey.Get(ctx, s.Store, s.Vault)
	if errors.Is(err, buildkey.ErrNoVault) {
		return GetBuildKey422JSONResponse{Error: noSecretsKey}, nil
	}
	if err != nil {
		return nil, err
	}
	return GetBuildKey200JSONResponse{PublicKey: public}, nil
}

func sshPort(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	p := int(n.Int64)
	return &p
}
