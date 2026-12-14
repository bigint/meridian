package api

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/fleet"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/regions"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) serversRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/regions", Handler: s.handleRegionsList},
		{Pattern: "GET /api/servers", Handler: s.handleServersList},
		{Pattern: "GET /api/servers/{id}", Handler: s.handleServerGet},
		{Pattern: "PUT /api/servers/{id}/location", Handler: s.handleServerLocationUpdate},
		{Pattern: "PUT /api/servers/{id}/region", Handler: s.handleServerRegionUpdate},
		{Pattern: "PUT /api/servers/{id}/edge", Handler: s.handleServerEdgeUpdate},
		{Pattern: "PUT /api/servers/{id}/builds", Handler: s.handleServerBuildsUpdate},
		{Pattern: "GET /api/deployments", Handler: s.handleRecentDeploymentsList},
	}
}

// handleRegionsList answers every region, with how many of its servers are alive.
func (s *AppState) handleRegionsList(w http.ResponseWriter, r *http.Request) error {
	nodes, err := servers.LiveNodes(r.Context(), s.Store.Read())
	if err != nil {
		return err
	}
	live := placement.NewFleet(nodes, nil)
	live.Judge(*s.Started)
	out := make([]model.RegionInfo, 0, len(regions.All))
	for _, region := range regions.All {
		out = append(out, model.RegionInfo{
			Code:        region.Code,
			City:        region.City,
			Country:     region.Country,
			LiveServers: live.AliveIn(region.Code),
		})
	}
	return httpapi.WriteJSON(w, http.StatusOK, out)
}

// handleServersList answers every server, by name.
func (s *AppState) handleServersList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db, err := s.Store.Read().Begin(ctx)
	if err != nil {
		return err
	}
	defer db.Rollback(ctx)
	summaries, err := loadSummaries(ctx, db, s.World.Now().Targets, store.Now())
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ServerList{Servers: summaries})
}

// handleServerGet answers one server and its cells.
func (s *AppState) handleServerGet(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	now := store.Now()
	db, err := s.Store.Read().Begin(ctx)
	if err != nil {
		return err
	}
	defer db.Rollback(ctx)
	found, err := servers.Get(ctx, db, id)
	if err != nil {
		return err
	}
	if found == nil || found.DeletedAt != nil {
		return httpapi.ErrNotFound("server")
	}
	server := *found
	presence.Default.Overlay(&server)
	var running int64
	err = db.QueryRow(ctx,
		"SELECT COUNT(*) FROM placements WHERE server_id = $1 AND state = 'running'", id).
		Scan(&running)
	if err != nil {
		return err
	}
	filters := fleet.Filters{ServerID: &id}
	world := s.World.Now()
	board, err := fleet.LoadBoard(ctx, db, world.Targets, filters, now)
	if err != nil {
		return err
	}
	db.Rollback(ctx)

	stray := board.StrayCounts()[id]
	return httpapi.WriteJSON(w, http.StatusOK, model.ServerDetail{
		Server:           serverSummary(fleet.NewHost(server, now), int(running), stray),
		Edge:             server.Edge,
		PublicIPv4:       addressText(server.PublicIPv4),
		PublicIPv6:       addressText(server.PublicIPv6),
		Nameserver:       server.Nameserver,
		BuildConcurrency: server.BuildConcurrency,
		Board:            serverBoardJSON(&board),
		PrivateAddress:   server.PrivateAddress,
		PrivateName:      server.PrivateName,
		Subnet:           join.SubnetOf(server.NodeIndex),
		LogShipping:      logShipping(server),
	})
}

// logShipping is how the server's agent last said its logs ship; nil before it said.
func logShipping(server servers.Server) *model.LogShipping {
	if server.CollectHealth == nil {
		return nil
	}
	var sources map[string]proto.SourceHealth
	if err := json.Unmarshal(server.CollectHealth, &sources); err != nil {
		slog.Warn("read a server's collection health", "server_id", server.ID, "error", err.Error())
		return nil
	}
	logs, ok := sources[proto.TableLogs.String()]
	if !ok {
		return nil
	}
	return &model.LogShipping{
		LastBatchAt:   logs.LastBatchAt,
		RowsDropped1h: logs.RowsDropped1h,
		LastError:     logs.LastError,
	}
}

// handleServerLocationUpdate places a server on the map; null latitude and longitude take it off.
func (s *AppState) handleServerLocationUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.LocationRequest](r)
	if err != nil {
		return err
	}
	latitude, longitude := body.Latitude, body.Longitude
	invalid := form.FieldErrors{}
	checkCoordinates(&invalid, latitude, longitude)
	if err := invalid.Err(); err != nil {
		return err
	}
	// A server with no region yet starts in the nearest one.
	var nearest *string
	if latitude != nil && longitude != nil {
		code := regions.Nearest(*latitude, *longitude).Code
		nearest = &code
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	updated, err := tx.Exec(ctx,
		`UPDATE servers SET latitude = $1, longitude = $2, region = COALESCE(region, $3),
           updated_at = $4
         WHERE id = $5 AND deleted_at IS NULL`,
		latitude, longitude, nearest, store.Now(), id)
	if err != nil {
		return err
	}
	if updated.RowsAffected() == 0 {
		return httpapi.ErrNotFound("server")
	}
	details := map[string]any{"latitude": latitude, "longitude": longitude}
	if err := audit.Record(ctx, tx, me.User.Actor(), "server.location", audit.NewTarget("server", id), details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServerTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServerRegionUpdate puts a server in a region; copies on it that the region no longer holds
// move at the next placement pass.
func (s *AppState) handleServerRegionUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.RegionRequest](r)
	if err != nil {
		return err
	}
	region, ok := regions.Get(body.Region)
	if !ok {
		return form.Invalid("region", "Pick a region.")
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	changed, err := tx.Exec(ctx,
		"UPDATE servers SET region = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL",
		region.Code, store.Now(), id)
	if err != nil {
		return err
	}
	if changed.RowsAffected() == 0 {
		return httpapi.ErrNotFound("server")
	}
	details := map[string]any{"region": region.Code}
	if err := audit.Record(ctx, tx, me.User.Actor(), "server.region", audit.NewTarget("server", id), details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if _, err := placement.Repin(ctx, s.Store, store.Now(), *s.Started); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServerTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServerEdgeUpdate sets whether a node takes public traffic, the addresses visitors reach it
// at, and whether it answers DNS for the edge address.
func (s *AppState) handleServerEdgeUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.EdgeRequest](r)
	if err != nil {
		return err
	}
	ipv4, err := publicAddressInput("public_ipv4", body.PublicIPv4, true)
	if err != nil {
		return err
	}
	ipv6, err := publicAddressInput("public_ipv6", body.PublicIPv6, false)
	if err != nil {
		return err
	}
	if body.Nameserver && !body.Edge {
		return form.Invalid("nameserver", "A nameserver must take public traffic.")
	}
	if body.Nameserver && ipv4 == nil {
		return form.Invalid("nameserver", "A nameserver needs a public IPv4 address.")
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if !body.Edge {
		var others bool
		err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM servers
               WHERE edge AND deleted_at IS NULL AND node_index IS NOT NULL AND id <> $1)`,
			id).Scan(&others)
		if err != nil {
			return err
		}
		if !others {
			return httpapi.ErrMessage(http.StatusConflict,
				"This is the only edge server, so the public domains would stop answering: turn edge on for another server first")
		}
	}
	now := store.Now()
	changed, err := tx.Exec(ctx,
		`UPDATE servers
            SET edge = $1, public_ipv4 = $2, public_ipv6 = $3, nameserver = $4,
                nameserver_since = CASE WHEN NOT $4 THEN NULL ELSE COALESCE(nameserver_since, $5) END,
                updated_at = $5
          WHERE id = $6 AND deleted_at IS NULL`,
		body.Edge, ipv4, ipv6, body.Nameserver, now, id)
	if err != nil {
		return err
	}
	if changed.RowsAffected() == 0 {
		return httpapi.ErrNotFound("server")
	}
	details := map[string]any{
		"edge":        body.Edge,
		"public_ipv4": addressText(ipv4),
		"public_ipv6": addressText(ipv6),
		"nameserver":  body.Nameserver,
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "server.edge", audit.NewTarget("server", id), details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(append(s.World.ServerTopics(id), hub.TopicSettings))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// publicAddressInput is the field's address, nil when blank; an address visitors can't reach, or
// of the wrong family, is refused.
func publicAddressInput(field string, raw *string, ipv4 bool) (*netip.Addr, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	addr, ok := edge.PublicAddress(*raw)
	if !ok || addr.Is4() != ipv4 {
		return nil, form.Invalid(field, "Enter the address visitors reach this server at.")
	}
	return &addr, nil
}

func addressText(addr *netip.Addr) *string {
	if addr == nil {
		return nil
	}
	text := addr.String()
	return &text
}

// handleServerBuildsUpdate sets how many builds a builder runs at once.
func (s *AppState) handleServerBuildsUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.BuildsRequest](r)
	if err != nil {
		return err
	}
	if body.BuildConcurrency < 1 {
		return form.Invalid("build_concurrency", "must be 1 or more")
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	changed, err := tx.Exec(ctx,
		`UPDATE servers SET build_concurrency = $1, updated_at = $2
         WHERE id = $3 AND deleted_at IS NULL`,
		body.BuildConcurrency, store.Now(), id)
	if err != nil {
		return err
	}
	if changed.RowsAffected() == 0 {
		return httpapi.ErrNotFound("server")
	}
	details := map[string]any{"build_concurrency": body.BuildConcurrency}
	if err := audit.Record(ctx, tx, me.User.Actor(), "server.builds", audit.NewTarget("server", id), details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServerTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// checkCoordinates wants both coordinates or neither, never half a place.
func checkCoordinates(invalid *form.FieldErrors, latitude *float64, longitude *float64) {
	if latitude != nil && !(*latitude >= -90 && *latitude <= 90) {
		invalid.Add("latitude", "must be in -90..90")
	}
	if longitude != nil && !(*longitude >= -180 && *longitude <= 180) {
		invalid.Add("longitude", "must be in -180..180")
	}
	switch {
	case latitude != nil && longitude == nil:
		invalid.Add("longitude", "is required with a latitude")
	case latitude == nil && longitude != nil:
		invalid.Add("latitude", "is required with a longitude")
	}
}

// loadSummaries is every server, by name then id, with how many containers run on each and how
// many are stray. Pass a read transaction.
func loadSummaries(ctx context.Context, db store.DB, targets *placement.Targets, now time.Time) ([]model.ServerSummary, error) {
	rows, err := db.Query(ctx,
		`SELECT server_id, COUNT(*) AS running FROM placements
         WHERE state = 'running' GROUP BY server_id`)
	if err != nil {
		return nil, err
	}
	running := map[uuid.UUID]int{}
	var serverID uuid.UUID
	var count int64
	_, err = pgx.ForEachRow(rows, []any{&serverID, &count}, func() error {
		running[serverID] = int(count)
		return nil
	})
	if err != nil {
		return nil, err
	}
	board, err := fleet.LoadBoard(ctx, db, targets, fleet.Filters{}, now)
	if err != nil {
		return nil, err
	}
	stray := board.StrayCounts()
	hosts := slices.Collect(maps.Values(board.Servers))
	slices.SortFunc(hosts, func(a, b fleet.Host) int {
		return cmp.Or(strings.Compare(a.Name(), b.Name()), placement.CompareUUID(a.ID(), b.ID()))
	})
	summaries := make([]model.ServerSummary, 0, len(hosts))
	for _, host := range hosts {
		summaries = append(summaries, serverSummary(host, running[host.ID()], stray[host.ID()]))
	}
	return summaries, nil
}

func serverSummary(host fleet.Host, running int, stray int) model.ServerSummary {
	server := host.Server
	roles := make([]string, 0, len(server.Roles))
	for _, role := range server.Roles {
		roles = append(roles, role.String())
	}
	return model.ServerSummary{
		Roles:        roles,
		Running:      running,
		Stray:        stray,
		ID:           server.ID,
		Name:         server.Name,
		ShortName:    server.ShortName(),
		Hostname:     server.Hostname,
		Labels:       model.StringMap(server.Labels),
		Latitude:     server.Latitude,
		Longitude:    server.Longitude,
		AgentVersion: server.AgentVersion,
		LastSeenAt:   server.LastSeenAt,
		Reporting:    host.Reporting,
		Stale:        host.Stale,
		LiveNode:     server.IsLiveNode(),
		Region:       server.Region,
		DiskUsed:     server.DiskUsed,
		DiskFree:     server.DiskFree,
	}
}
