package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// DefaultInterval is an agent's interval when it sends none.
	DefaultInterval = 15 * time.Second
	// StaleAfter is the least a server must be silent to count as stale.
	StaleAfter = 3 * DefaultInterval
	// ReclaimAfter is how long a server with services on it must be silent
	// before a new machine id may claim it (a rebuilt machine).
	ReclaimAfter = 10 * time.Minute
)

// Rejected is a snapshot the job turns away; the agent already had its 202.
type Rejected struct{ Reason string }

func (r *Rejected) Error() string { return r.Reason }

const (
	boundElsewhere = "This token belongs to another server. Give each server its own token, or use a fleet token"
	ownToken       = "This server has a token of its own. Use that token, or revoke it to report with a fleet token"
)

// Service checks and applies snapshots against the store.
type Service struct {
	Store *store.Store
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// StaleAfterFor is how long a server may be silent before it is stale:
// three of its agent's intervals, and never less than StaleAfter.
func StaleAfterFor(interval sql.NullInt64) time.Duration {
	d := DefaultInterval
	if interval.Valid && interval.Int64 > 0 {
		d = time.Duration(interval.Int64) * time.Second
	}
	return max(3*d, StaleAfter)
}

// Stale says whether a reporting server's agent has gone quiet.
func Stale(server db.Server, now time.Time) bool {
	return server.LastSeenAt.Valid && server.LastSeenAt.Time.Before(now.Add(-StaleAfterFor(server.IntervalSeconds)))
}

// Reclaimable says whether a server with services on it has been silent long enough
// for a new machine id to take it: past ReclaimAfter, and stale too, since an
// agent that reports every 15 minutes is alive between its snapshots.
func Reclaimable(server db.Server, now time.Time) bool {
	return server.LastSeenAt.Valid && server.LastSeenAt.Time.Before(now.Add(-max(ReclaimAfter, StaleAfterFor(server.IntervalSeconds))))
}

// Check returns the token errors the request should refuse with, so the
// agent hears them.
func (s *Service) Check(ctx context.Context, snap *Snapshot, token db.AgentToken) ([]string, error) {
	if snap.MachineID == "" {
		return nil, nil
	}
	q := db.New(s.Store.ReadDB())
	now := s.now()
	// The token as it stands now: a snapshot applied since may have bound it.
	if fresh, err := q.GetAgentToken(ctx, token.ID); err == nil {
		token = fresh
	}
	elsewhere, err := boundElsewhereTo(ctx, q, token, snap.MachineID, now)
	if err != nil {
		return nil, err
	}
	if elsewhere {
		return []string{boundElsewhere}, nil
	}
	server, err := q.GetServerByMachineID(ctx, nullString(snap.MachineID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("check snapshot: %w", err)
	}
	ok, err := speaksFor(ctx, q, server.ID, token)
	if err != nil {
		return nil, err
	}
	if !ok {
		return []string{ownToken}, nil
	}
	return nil, nil
}

// Apply finds or claims the snapshot's server and records what it runs, in
// one write transaction. It returns whether pages would now draw anything
// differently. A *Rejected error means the snapshot was turned away.
func (s *Service) Apply(ctx context.Context, snap *Snapshot, tokenID int64) (bool, error) {
	var changed bool
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		now := s.now()
		token, err := q.GetAgentToken(ctx, tokenID)
		if err != nil {
			return fmt.Errorf("apply snapshot: token: %w", err)
		}
		if err := agents.Touch(ctx, q, token, now); err != nil {
			return err
		}
		server, err := s.claim(ctx, q, snap, token, now)
		if err != nil {
			return err
		}

		wasQuiet := !server.LastSeenAt.Valid || Stale(server, now)
		report := db.UpdateServerReportParams{
			MachineID:       nullString(snap.MachineID),
			Labels:          labelMap(snap.Labels),
			AgentVersion:    sql.NullString{String: snap.AgentVersion, Valid: true},
			IntervalSeconds: sql.NullInt64{Int64: int64(snap.Interval), Valid: snap.Interval > 0},
			Latitude:        server.Latitude,
			Longitude:       server.Longitude,
			LastSeenAt:      store.NullTime{Time: store.Time{Time: now}, Valid: true},
			UpdatedAt:       store.Time{Time: now},
			ID:              server.ID,
		}
		if lat, lng, ok := snap.Location(); ok {
			report.Latitude = sql.NullFloat64{Float64: lat, Valid: true}
			report.Longitude = sql.NullFloat64{Float64: lng, Valid: true}
		}
		serverChanged := report.MachineID != server.MachineID || !sameLabels(report.Labels, server.Labels) ||
			report.AgentVersion != server.AgentVersion || report.IntervalSeconds != server.IntervalSeconds ||
			report.Latitude != server.Latitude || report.Longitude != server.Longitude
		if err := q.UpdateServerReport(ctx, report); err != nil {
			return fmt.Errorf("apply snapshot: server: %w", err)
		}
		if snap.MemoryFree != nil {
			if err := q.SetServerMemoryFree(ctx, db.SetServerMemoryFreeParams{MemoryFree: sql.NullInt64{Int64: *snap.MemoryFree, Valid: true}, ID: server.ID}); err != nil {
				return fmt.Errorf("apply snapshot: memory: %w", err)
			}
		}

		if snap.Collect != "" {
			if err := q.SetCollectHealth(ctx, db.SetCollectHealthParams{
				CollectHealth:     sql.NullString{String: snap.Collect, Valid: true},
				CollectReportedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true},
				ID:                server.ID,
			}); err != nil {
				return fmt.Errorf("apply snapshot: collect health: %w", err)
			}
		}

		placementsChanged, err := s.recordPlacements(ctx, q, snap, server.ID, now)
		if err != nil {
			return err
		}
		changed = placementsChanged || serverChanged || wasQuiet
		return nil
	})
	return changed, err
}

// claim finds the server this snapshot speaks for, in the order the agent
// protocol documents, or makes one.
func (s *Service) claim(ctx context.Context, q *db.Queries, snap *Snapshot, token db.AgentToken, now time.Time) (db.Server, error) {
	elsewhere, err := boundElsewhereTo(ctx, q, token, snap.MachineID, now)
	if err != nil {
		return db.Server{}, err
	}
	if elsewhere {
		return db.Server{}, &Rejected{"This token belongs to another server"}
	}

	server, found, err := s.find(ctx, q, snap, token, now)
	if err != nil {
		return db.Server{}, err
	}
	if !found {
		server, err = q.CreateAgentServer(ctx, db.CreateAgentServerParams{Name: snap.Hostname, Hostname: snap.Hostname, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return db.Server{}, fmt.Errorf("apply snapshot: create server: %w", err)
		}
	}

	// A rebuild that reported before the old machine had been silent long
	// enough made a row of its own. Once it has, that row moves onto Git's.
	if server.MachineID.String == snap.MachineID {
		assigned, err := q.ServerHasAssignments(ctx, sql.NullInt64{Int64: server.ID, Valid: true})
		if err != nil {
			return db.Server{}, err
		}
		if !assigned {
			if other, ok, err := reclaimable(ctx, q, snap, token, now); err != nil {
				return db.Server{}, err
			} else if ok {
				server = other
			}
		}
	}

	ok, err := speaksFor(ctx, q, server.ID, token)
	if err != nil {
		return db.Server{}, err
	}
	if !ok {
		return db.Server{}, &Rejected{"This server has a token of its own"}
	}
	if err := releaseMachineID(ctx, q, snap.MachineID, server.ID, now); err != nil {
		return db.Server{}, err
	}
	if !token.Fleet && token.ServerID.Int64 != server.ID {
		if err := q.BindAgentToken(ctx, db.BindAgentTokenParams{ServerID: sql.NullInt64{Int64: server.ID, Valid: true}, UpdatedAt: store.Time{Time: now}, ID: token.ID}); err != nil {
			return db.Server{}, fmt.Errorf("apply snapshot: bind token: %w", err)
		}
	}
	return server, nil
}

// find is token.server || by machine id || an unclaimed server.
func (s *Service) find(ctx context.Context, q *db.Queries, snap *Snapshot, token db.AgentToken, now time.Time) (db.Server, bool, error) {
	if token.ServerID.Valid {
		server, err := q.GetServer(ctx, token.ServerID.Int64)
		if err == nil {
			return server, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return db.Server{}, false, err
		}
	}
	server, err := q.GetServerByMachineID(ctx, nullString(snap.MachineID))
	if err == nil {
		return server, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return db.Server{}, false, err
	}
	return unclaimed(ctx, q, snap, token, now)
}

// unclaimed matches Git's host exactly, then a reclaimable server, then the
// one unclaimed server sharing the host's first DNS label.
func unclaimed(ctx context.Context, q *db.Queries, snap *Snapshot, token db.AgentToken, now time.Time) (db.Server, bool, error) {
	if server, err := q.GetUnclaimedServerByHostname(ctx, snap.Hostname); err == nil {
		return server, true, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return db.Server{}, false, err
	}
	if server, err := q.GetUnclaimedServerByName(ctx, snap.Hostname); err == nil {
		return server, true, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return db.Server{}, false, err
	}
	if server, ok, err := reclaimable(ctx, q, snap, token, now); err != nil || ok {
		return server, ok, err
	}
	candidates, err := q.ListUnclaimedServers(ctx)
	if err != nil {
		return db.Server{}, false, err
	}
	matches := SharingFirstLabel(candidates, snap.Hostname)
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	return db.Server{}, false, nil
}

// reclaimable is a server with services on it, known by exactly this host, whose
// agent has gone silent: a rebuilt machine takes it back.
func reclaimable(ctx context.Context, q *db.Queries, snap *Snapshot, token db.AgentToken, now time.Time) (db.Server, bool, error) {
	rows, err := q.ListAssignedServersNamed(ctx, db.ListAssignedServersNamedParams{Host: snap.Hostname, MachineID: nullString(snap.MachineID)})
	if err != nil {
		return db.Server{}, false, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].Hostname == snap.Hostname && rows[j].Hostname != snap.Hostname
	})
	for _, server := range rows {
		if !Reclaimable(server, now) {
			continue
		}
		ok, err := speaksFor(ctx, q, server.ID, token)
		if err != nil {
			return db.Server{}, false, err
		}
		if ok {
			return server, true, nil
		}
	}
	return db.Server{}, false, nil
}

// boundElsewhereTo is a per-server token bound to another machine that may
// still be alive. Once its server is reclaimable, the token's new machine
// (a rebuild, booted with the same secret) takes the server back.
func boundElsewhereTo(ctx context.Context, q *db.Queries, token db.AgentToken, machineID string, now time.Time) (bool, error) {
	if !token.ServerID.Valid {
		return false, nil
	}
	bound, err := q.GetServer(ctx, token.ServerID.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bound.MachineID.Valid && bound.MachineID.String != "" && bound.MachineID.String != machineID && !Reclaimable(bound, now), nil
}

// speaksFor: a server with a token of its own is spoken for by that token
// only. A fleet token is one secret on many machines, so it may speak only
// for servers without a token of their own.
func speaksFor(ctx context.Context, q *db.Queries, serverID int64, token db.AgentToken) (bool, error) {
	if !token.Fleet {
		return true, nil
	}
	n, err := q.CountActiveTokensForServer(ctx, sql.NullInt64{Int64: serverID, Valid: true})
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

// releaseMachineID deletes the rows this machine made under its id that Git
// doesn't place, since machine ids are unique and it now reports as server.
func releaseMachineID(ctx context.Context, q *db.Queries, machineID string, serverID int64, now time.Time) error {
	own, err := q.ListServersWithMachineIDExcept(ctx, db.ListServersWithMachineIDExceptParams{MachineID: nullString(machineID), ID: serverID})
	if err != nil {
		return err
	}
	for _, server := range own {
		assigned, err := q.ServerHasAssignments(ctx, sql.NullInt64{Int64: server.ID, Valid: true})
		if err != nil {
			return err
		}
		if assigned {
			return &Rejected{"This machine already reports as " + server.Name}
		}
		if err := q.DeletePlacementsOfServer(ctx, server.ID); err != nil {
			return err
		}
		if err := q.UnbindTokensFromServer(ctx, db.UnbindTokensFromServerParams{UpdatedAt: store.Time{Time: now}, ServerID: sql.NullInt64{Int64: server.ID, Valid: true}}); err != nil {
			return err
		}
		if err := q.DeleteServer(ctx, server.ID); err != nil {
			return err
		}
	}
	return nil
}

// SharingFirstLabel returns the servers whose name or hostname starts with
// the same DNS label as host: web-1 for web-1.example.com. Never for IPs,
// whose first part is shared by their neighbours.
func SharingFirstLabel(servers []db.Server, host string) []db.Server {
	if IsIP(host) {
		return nil
	}
	label := strings.SplitN(host, ".", 2)[0]
	var out []db.Server
	for _, server := range servers {
		for _, name := range []string{server.Hostname, server.Name} {
			if !IsIP(name) && strings.SplitN(name, ".", 2)[0] == label {
				out = append(out, server)
				break
			}
		}
	}
	return out
}

// IsIP says whether host is an address: digits, dots and colons only.
func IsIP(host string) bool {
	if host == "" {
		return false
	}
	for _, r := range host {
		if !(r >= '0' && r <= '9') && r != '.' && r != ':' {
			return net.ParseIP(host) != nil
		}
	}
	return true
}

// shown is a placement's visible columns, compared to decide which rows a
// snapshot changes.
type shown struct {
	name, kind, service, role, image, version, state, health string
	appID, deployment                                        int64
	startedAt                                                string
}

func (s *Service) recordPlacements(ctx context.Context, q *db.Queries, snap *Snapshot, serverID int64, now time.Time) (bool, error) {
	appIDs, err := appIDsFor(ctx, q, snap)
	if err != nil {
		return false, err
	}
	existing, err := q.ListPlacementsShown(ctx, serverID)
	if err != nil {
		return false, fmt.Errorf("apply snapshot: placements: %w", err)
	}
	before := make(map[string]shown, len(existing))
	for _, p := range existing {
		before[p.ContainerID] = shown{
			name: p.Name, kind: p.Kind, service: p.Service.String, role: p.Role.String,
			image: p.Image.String, version: p.Version.String, state: p.State.String, health: p.Health.String,
			appID: p.ServiceID.Int64, deployment: p.DeploymentID.Int64, startedAt: timeKey(p.StartedAt),
		}
	}

	changed := false
	seen := map[string]bool{}
	for _, c := range snap.Containers {
		if c.ID == "" || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		row := db.UpsertPlacementParams{
			ServerID: serverID, ContainerID: c.ID, Name: c.Name, Kind: c.Kind,
			Service: presence(c.Service), Role: presence(c.Role),
			Image: sql.NullString{String: c.Image, Valid: true}, Version: presence(c.Version),
			State: presence(c.State), Health: presence(c.Health),
		}
		if c.Deployment > 0 {
			row.DeploymentID = sql.NullInt64{Int64: c.Deployment, Valid: true}
		}
		if c.Kind == "app" {
			if id, ok := appIDs[c.Service]; ok {
				row.ServiceID = sql.NullInt64{Int64: id, Valid: true}
			}
		}
		if c.StartedAt != nil {
			row.StartedAt = store.NullTime{Time: store.Time{Time: *c.StartedAt}, Valid: true}
		}
		next := shown{
			name: row.Name, kind: row.Kind, service: row.Service.String, role: row.Role.String,
			image: row.Image.String, version: row.Version.String, state: row.State.String, health: row.Health.String,
			appID: row.ServiceID.Int64, deployment: row.DeploymentID.Int64, startedAt: timeKey(row.StartedAt),
		}
		if was, ok := before[c.ID]; ok && was == next {
			continue
		}
		if err := q.UpsertPlacement(ctx, row); err != nil {
			return false, fmt.Errorf("apply snapshot: placement: %w", err)
		}
		changed = true
	}

	if !snap.Truncated {
		for id := range before {
			if seen[id] {
				continue
			}
			if err := q.DeletePlacement(ctx, db.DeletePlacementParams{ServerID: serverID, ContainerID: id}); err != nil {
				return false, fmt.Errorf("apply snapshot: delete placement: %w", err)
			}
			changed = true
		}
	}
	return changed, nil
}

// appIDsFor maps a container's service label to a service id for every container
// of one of Meridian's services: Kaji app "svc-<id>", for a service that
// still exists.
func appIDsFor(ctx context.Context, q *db.Queries, snap *Snapshot) (map[string]int64, error) {
	out := map[string]int64{}
	for _, c := range snap.Containers {
		if c.Kind != "app" {
			continue
		}
		id, ok := ServiceID(c.Service)
		if !ok {
			continue
		}
		if _, done := out[c.Service]; done {
			continue
		}
		exists, err := q.ServiceExists(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("apply snapshot: services: %w", err)
		}
		if exists {
			out[c.Service] = id
		}
	}
	return out, nil
}

// ServiceID reads the id out of a Kaji app name "svc-<id>".
func ServiceID(app string) (int64, bool) {
	rest, ok := strings.CutPrefix(app, "svc-")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

func timeKey(t store.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
}

func presence(s string) sql.NullString {
	if strings.TrimSpace(s) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

func labelMap(labels []Label) store.StringMap {
	m := store.StringMap{}
	for _, l := range labels {
		m[l.Key] = l.Value
	}
	return m
}

func sameLabels(a, b store.StringMap) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}
