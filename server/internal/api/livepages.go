package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/internal/fleet"
	"github.com/bigint/meridian/server/internal/live"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
)

// logTones is how many colours tell merged containers apart.
const logTones = 8

// logPlacement is a container as the logs viewer needs it.
type logPlacement struct {
	ID, ServerID                              int64
	ContainerID, Name, Kind, Role, ServerName string
}

// logSources are what the viewer needs about each container it merges: a
// short name that tells them apart, and a colour that stays the same for the
// same container whenever the set doesn't change.
func logSources(ps []logPlacement) []LogSource {
	perServer := map[int64]int{}
	for _, p := range ps {
		perServer[p.ServerID]++
	}
	sorted := slices.Clone(ps)
	slices.SortStableFunc(sorted, func(a, b logPlacement) int {
		return cmp.Or(cmp.Compare(a.ServerName, b.ServerName), cmp.Compare(a.Name, b.Name))
	})
	tones := map[int64]int{}
	for i, p := range sorted {
		tones[p.ID] = i % logTones
	}
	out := make([]LogSource, 0, len(ps))
	for _, p := range ps {
		label := fleet.Server{Server: db.Server{Name: p.ServerName}}.ShortName()
		if perServer[p.ServerID] > 1 {
			extra := p.Role
			if extra == "" {
				extra = p.Kind
			}
			label += " · " + extra
		}
		out = append(out, LogSource{Id: p.ID, Label: label, Server: p.ServerName, Title: p.Name + " on " + p.ServerName, Tone: tones[p.ID]})
	}
	return out
}

// logTargets are, for kamal-proxy's request lines, the containers it can
// send a request to, by the short id Kamal deploys them with, named with a
// short version.
func (s *server) logTargets(ctx context.Context, ps []logPlacement) (StringMap, error) {
	var servers []int64
	for _, p := range ps {
		if p.Kind == "proxy" {
			servers = append(servers, p.ServerID)
		}
	}
	out := StringMap{}
	if len(servers) == 0 {
		return out, nil
	}
	rows, err := db.New(s.Store.ReadDB()).ListAppContainersOnServers(ctx, servers)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		name := r.Name
		if v := r.Version.String; v != "" {
			short := v
			if len([]rune(short)) > 12 {
				short = string([]rune(short)[:12])
			}
			name = strings.TrimSuffix(r.Name, v) + short
		}
		id := r.ContainerID
		if len(id) > 12 {
			id = id[:12]
		}
		out[id] = name
	}
	return out, nil
}

func distinctServers(ps []logPlacement) int {
	seen := map[int64]bool{}
	for _, p := range ps {
		seen[p.ServerID] = true
	}
	return len(seen)
}

func (s *server) logView(ctx context.Context, stream string, ps []logPlacement, subject ...string) (LogView, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return LogView{}, err
	}
	targets, err := s.logTargets(ctx, ps)
	if err != nil {
		return LogView{}, err
	}
	return LogView{
		Stream: LogViewStream(stream), Grant: s.Live.Grants.Grant(u.ID, append([]string{stream}, subject...)...),
		Sources: logSources(ps), Targets: targets, ServersCount: distinctServers(ps),
	}, nil
}

func (s *server) AppLogs(ctx context.Context, req AppLogsRequestObject) (AppLogsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	app, err := q.GetApp(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return AppLogs404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := q.ListCurrentPlacementsOfApp(ctx, sql.NullInt64{Int64: app.ID, Valid: true})
	if err != nil {
		return nil, err
	}
	var ps []logPlacement
	var ids []string
	for _, r := range rows {
		ps = append(ps, logPlacement{r.ID, r.ServerID, r.ContainerID, r.Name, r.Kind, r.Role.String, r.ServerName})
		ids = append(ids, fmt.Sprint(r.ID))
	}
	out, err := s.logView(ctx, "logs", ps, ids...)
	if err != nil {
		return nil, err
	}
	out.App = &NamedRef{Id: app.ID, Name: gitsync.AppName(app.Service, app.Destination)}
	return AppLogs200JSONResponse(out), nil
}

func (s *server) PlacementLogs(ctx context.Context, req PlacementLogsRequestObject) (PlacementLogsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	p, err := q.GetPlacementWithServer(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return PlacementLogs404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	ps := []logPlacement{{p.ID, p.ServerID, p.ContainerID, p.Name, p.Kind, p.Role.String, p.ServerName}}
	out, err := s.logView(ctx, "logs", ps, fmt.Sprint(p.ID))
	if err != nil {
		return nil, err
	}
	out.Placement = &struct {
		App     *NamedRef `json:"app"`
		Id      int64     `json:"id"`
		Name    string    `json:"name"`
		Running bool      `json:"running"`
		Server  NamedRef  `json:"server"`
		State   *string   `json:"state"`
	}{Id: p.ID, Name: p.Name, Running: p.State.String == "running", Server: NamedRef{Id: p.ServerID, Name: p.ServerName}, State: nullString(p.State)}
	if p.AppID.Valid {
		if app, err := q.GetApp(ctx, p.AppID.Int64); err == nil {
			out.Placement.App = &NamedRef{Id: app.ID, Name: gitsync.AppName(app.Service, app.Destination)}
		}
	}
	return PlacementLogs200JSONResponse(out), nil
}

func (s *server) AppTraffic(ctx context.Context, req AppTrafficRequestObject) (AppTrafficResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	app, err := q.GetApp(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return AppTraffic404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := q.ListProxiesOfApp(ctx, sql.NullInt64{Int64: app.ID, Valid: true})
	if err != nil {
		return nil, err
	}
	var ps []logPlacement
	for _, r := range rows {
		ps = append(ps, logPlacement{r.ID, r.ServerID, r.ContainerID, r.Name, r.Kind, r.Role.String, r.ServerName})
	}
	out, err := s.logView(ctx, "traffic", ps, fmt.Sprint(app.ID))
	if err != nil {
		return nil, err
	}
	out.App = &NamedRef{Id: app.ID, Name: gitsync.AppName(app.Service, app.Destination)}
	return AppTraffic200JSONResponse(out), nil
}

func (s *server) FleetTraffic(ctx context.Context, _ FleetTrafficRequestObject) (FleetTrafficResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	rows, err := q.ListProxies(ctx)
	if err != nil {
		return nil, err
	}
	var ps []logPlacement
	for _, r := range rows {
		ps = append(ps, logPlacement{r.ID, r.ServerID, r.ContainerID, r.Name, r.Kind, r.Role.String, r.ServerName})
	}
	out, err := s.logView(ctx, "traffic", ps, live.Fleet)
	if err != nil {
		return nil, err
	}
	n, err := q.CountProxyServers(ctx)
	if err != nil {
		return nil, err
	}
	out.ProxyServers = int(n)
	return FleetTraffic200JSONResponse(out), nil
}

// serveLive is /live: a signed-in browser's stream. The hub checks the grant.
func (d Deps) serveLive(w http.ResponseWriter, r *http.Request) {
	sess, user, err := d.resume(r)
	if err != nil {
		d.Log.Error("resume session failed", "path", r.URL.Path, "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if sess.ID == 0 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	d.Live.ServeViewer(w, r, user.ID, sess.ID)
}
