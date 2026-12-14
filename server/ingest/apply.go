package ingest

// A token bound to one server can't report for another; a removed server stays removed until it
// joins again. A snapshot from the token's own server and machine is routine: it reads first, then
// locks only its server when something changed. Anything else (a first claim, a rebuild, a
// takeover) takes the global lock.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/regions"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

const (
	otherServer = "This token belongs to another server. Each server reports with its own token"
	ownToken    = "This server has a token of its own. Report with that token"
	noServer    = "This token's server is gone. Join this server again from Servers, Add server"
	revoked     = "This token was revoked"
	removed     = "This server was removed from Meridian"
)

// rejected is a snapshot refused for a reason the agent is told.
type rejected struct {
	Reason string
}

func (e *rejected) Error() string {
	return e.Reason
}

var errNoToken = errors.New("apply snapshot: no such token")

// wrap says the snapshot couldn't be applied; a refusal and a missing token stay as they are.
func wrap(err error) error {
	var rejected *rejected
	if err == nil || errors.As(err, &rejected) || errors.Is(err, errNoToken) {
		return err
	}
	return fmt.Errorf("apply snapshot: %w", err)
}

// check is what is refused in the request, so the agent hears it.
func check(ctx context.Context, st *store.Store, snap snapshot, token agents.Token) ([]string, error) {
	problems, err := checkIn(ctx, st.Read(), snap, token)
	return problems, wrap(err)
}

func checkIn(ctx context.Context, db store.DB, snap snapshot, token agents.Token) ([]string, error) {
	now := store.Now()
	// As it stands now: a snapshot applied since may have bound it.
	current, err := agents.Get(ctx, db, token.ID)
	if err != nil {
		return nil, err
	}
	if current != nil {
		token = *current
	}
	if token.RevokedAt != nil {
		return []string{revoked}, nil
	}
	bound, err := boundElsewhere(ctx, db, token, snap.MachineID, now)
	if err != nil {
		return nil, err
	}
	if bound {
		return []string{otherServer}, nil
	}
	server, err := byMachineID(ctx, db, snap.MachineID)
	if err != nil || server == nil {
		return nil, err
	}
	if server.DeletedAt != nil {
		return []string{removed}, nil
	}
	speaks, err := speaksFor(ctx, db, *server, token, now)
	if err != nil {
		return nil, err
	}
	if !speaks {
		return []string{ownToken}, nil
	}
	return nil, nil
}

// apply applies a snapshot; the server's id when a page now shows it differently.
func apply(ctx context.Context, st *store.Store, snap snapshot, tokenID uuid.UUID) (uuid.UUID, bool, error) {
	server, changed, err := applyIn(ctx, st, snap, tokenID)
	return server, changed, wrap(err)
}

func applyIn(ctx context.Context, st *store.Store, snap snapshot, tokenID uuid.UUID) (uuid.UUID, bool, error) {
	now := store.Now()
	db := st.Read()
	token, err := liveToken(ctx, db, tokenID)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	server, err := routine(ctx, db, snap, token, now)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	if server == nil {
		return applyClaimed(ctx, st, snap, tokenID)
	}
	wasQuiet := server.LastSeenAt == nil || presence.Stale(*server, now)
	unchanged := server.LastSeenAt != nil && !newNoted(*server, snap).differs(*server)
	if unchanged {
		differs, err := placementsDiffer(ctx, db, snap, server.ID)
		if err != nil {
			return uuid.UUID{}, false, err
		}
		unchanged = !differs
	}
	if unchanged {
		hear(server.ID, snap, now)
		return server.ID, wasQuiet, nil
	}

	tx, err := st.WriteIn(ctx, store.ScopeServer(server.ID))
	if err != nil {
		return uuid.UUID{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Again under the lock: a global writer may have removed, revoked or rebound it since.
	token, err = liveToken(ctx, tx, tokenID)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	server, err = routine(ctx, tx, snap, token, now)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	if server == nil {
		_ = tx.Rollback(context.Background())
		return applyClaimed(ctx, st, snap, tokenID)
	}
	serverChanged, err := note(ctx, tx, *server, snap, now)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	placementsChanged, err := recordPlacements(ctx, tx, snap, server.ID)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.UUID{}, false, err
	}
	hear(server.ID, snap, now)
	return server.ID, serverChanged || placementsChanged || wasQuiet, nil
}

// applyClaimed: a claim may move a machine id, take over a server or delete one, across
// servers.
func applyClaimed(ctx context.Context, st *store.Store, snap snapshot, tokenID uuid.UUID) (uuid.UUID, bool, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Taken once the write lock is held, so last_seen_at never lags a commit that waited for it.
	now := store.Now()
	token, err := liveToken(ctx, tx, tokenID)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	server, tookOver, err := claim(ctx, tx, snap, token, now)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	wasQuiet := server.LastSeenAt == nil || presence.Stale(server, now)
	serverChanged, err := note(ctx, tx, server, snap, now)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	placementsChanged, err := recordPlacements(ctx, tx, snap, server.ID)
	if err != nil {
		return uuid.UUID{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.UUID{}, false, err
	}
	hear(server.ID, snap, now)
	return server.ID, placementsChanged || serverChanged || wasQuiet || tookOver, nil
}

func liveToken(ctx context.Context, db store.DB, id uuid.UUID) (agents.Token, error) {
	token, err := agents.Get(ctx, db, id)
	if err != nil {
		return agents.Token{}, err
	}
	if token == nil {
		return agents.Token{}, errNoToken
	}
	if token.RevokedAt != nil {
		return agents.Token{}, &rejected{Reason: revoked}
	}
	return *token, nil
}

// routine is the token's own server on the machine it already has, with no older server of
// that name to take over; nil when it isn't.
func routine(ctx context.Context, db store.DB, snap snapshot, token agents.Token, now time.Time) (*servers.Server, error) {
	if token.ServerID == nil {
		return nil, nil
	}
	server, err := freshServer(ctx, db, *token.ServerID)
	if err != nil || server == nil {
		return nil, err
	}
	if server.DeletedAt != nil || server.MachineID == nil || *server.MachineID != snap.MachineID {
		return nil, nil
	}
	if server.IsLiveNode() {
		old, err := reclaimableNamed(ctx, db, snap, token, now)
		if err != nil || old != nil {
			return nil, err
		}
	}
	return server, nil
}

// hear: liveness, free memory and disk, and collection health live in memory until the next
// checkpoint.
func hear(server uuid.UUID, snap snapshot, now time.Time) {
	var collect []byte
	if snap.Collect != nil {
		if value, err := json.Marshal(snap.Collect, json.Deterministic(true)); err == nil {
			collect = value
		}
	}
	presence.Default.HeardAgent(server, now, snap.MemoryFree, snap.Disk, collect)
}

// noted is what the agent says of its server, as the servers row keeps it.
type noted struct {
	MachineID    string
	Labels       map[string]string
	AgentVersion string
	Latitude     *float64
	Longitude    *float64
}

func newNoted(server servers.Server, snap snapshot) noted {
	noted := noted{
		MachineID:    snap.MachineID,
		Labels:       snap.Labels,
		AgentVersion: snap.AgentVersion,
		Latitude:     server.Latitude,
		Longitude:    server.Longitude,
	}
	if lat, lng, ok := snap.location(); ok {
		noted.Latitude = &lat
		noted.Longitude = &lng
	}
	return noted
}

func (n noted) differs(server servers.Server) bool {
	return server.MachineID == nil || *server.MachineID != n.MachineID ||
		!maps.Equal(server.Labels, n.Labels) ||
		server.AgentVersion == nil || *server.AgentVersion != n.AgentVersion ||
		!sameFloat(server.Latitude, n.Latitude) ||
		!sameFloat(server.Longitude, n.Longitude)
}

func sameFloat(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// note is true if a page now shows the server differently. It raises last_seen_at too, as
// the row is written anyway.
func note(ctx context.Context, db store.DB, server servers.Server, snap snapshot, now time.Time) (bool, error) {
	noted := newNoted(server, snap)
	changed := noted.differs(server)
	// A server with no region yet starts in the nearest one to its place.
	var nearest *string
	if noted.Latitude != nil && noted.Longitude != nil {
		code := regions.Nearest(*noted.Latitude, *noted.Longitude).Code
		nearest = &code
	}
	labels, err := json.Marshal(noted.Labels, json.Deterministic(true))
	if err != nil {
		return false, err
	}
	_, err = db.Exec(ctx,
		`UPDATE servers SET machine_id = $1, labels = $2, agent_version = $3,
           latitude = $4, longitude = $5, region = COALESCE(region, $8),
           last_seen_at = GREATEST(last_seen_at, $6), updated_at = $6
         WHERE id = $7`,
		noted.MachineID, string(labels), noted.AgentVersion, noted.Latitude, noted.Longitude,
		now, server.ID, nearest,
	)
	if err != nil {
		return false, err
	}
	return changed || (server.Region == nil && nearest != nil), nil
}

// claim is the token's server, which now reports from this machine, and whether it took over
// an older server of its name.
func claim(ctx context.Context, db store.DB, snap snapshot, token agents.Token, now time.Time) (servers.Server, bool, error) {
	machine := snap.MachineID
	bound, err := boundElsewhere(ctx, db, token, machine, now)
	if err != nil {
		return servers.Server{}, false, err
	}
	if bound {
		return servers.Server{}, false, &rejected{Reason: otherServer}
	}
	if token.ServerID == nil {
		return servers.Server{}, false, &rejected{Reason: noServer}
	}
	server, err := freshServer(ctx, db, *token.ServerID)
	if err != nil {
		return servers.Server{}, false, err
	}
	if server == nil {
		return servers.Server{}, false, &rejected{Reason: noServer}
	}
	if server.DeletedAt != nil {
		return servers.Server{}, false, &rejected{Reason: removed}
	}

	// A rebuild joins with a new machine id; once the old one is silent long enough, a live node
	// takes it over.
	tookOver := false
	if server.MachineID != nil && *server.MachineID == machine && server.IsLiveNode() {
		old, err := reclaimableNamed(ctx, db, snap, token, now)
		if err != nil {
			return servers.Server{}, false, err
		}
		if old != nil {
			if err := takeOver(ctx, db, *old, *server, now); err != nil {
				return servers.Server{}, false, err
			}
			tookOver = true
		}
	}

	if err := releaseMachineID(ctx, db, machine, server.ID, now); err != nil {
		return servers.Server{}, false, err
	}
	return *server, tookOver, nil
}

// takeOver removes old as the Servers page does, so its node index and agent tokens go.
func takeOver(ctx context.Context, db store.DB, old servers.Server, next servers.Server, now time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO service_nodes (service_id, server_id)
         SELECT service_id, $1 FROM service_nodes WHERE server_id = $2
         ON CONFLICT DO NOTHING`,
		next.ID, old.ID,
	)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx,
		`UPDATE deployments SET nodes = array_replace(nodes, $2, $1)
         WHERE status IN ('deploying', 'active') AND $2 = ANY(nodes)`,
		next.ID, old.ID,
	)
	if err != nil {
		return err
	}
	_, err = join.Delete(ctx, db, old.ID, now)
	return err
}

// reclaimableNamed is an older node of the snapshot's host name that this token may take over;
// nil when there is none. Only a node: a builder or control server sharing a hostname is never
// taken.
func reclaimableNamed(ctx context.Context, db store.DB, snap snapshot, token agents.Token, now time.Time) (*servers.Server, error) {
	host := snap.Hostname
	rows, err := db.Query(ctx,
		`SELECT id, hostname = $1 AS by_hostname FROM servers
           WHERE (hostname = $1 OR name = $1) AND machine_id IS NOT NULL AND machine_id != $2
             AND deleted_at IS NULL AND node_index IS NOT NULL
           ORDER BY id`,
		host, snap.MachineID,
	)
	if err != nil {
		return nil, err
	}
	var first, rest []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var byHostname bool
		if err := rows.Scan(&id, &byHostname); err != nil {
			rows.Close()
			return nil, err
		}
		if byHostname {
			first = append(first, id)
		} else {
			rest = append(rest, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range append(first, rest...) {
		server, err := freshServer(ctx, db, id)
		if err != nil {
			return nil, err
		}
		if server == nil || !presence.Reclaimable(*server, now) {
			continue
		}
		speaks, err := speaksFor(ctx, db, *server, token, now)
		if err != nil {
			return nil, err
		}
		if speaks {
			return server, nil
		}
	}
	return nil, nil
}

// boundElsewhere says whether the token's server reports from another machine. Once that
// server is reclaimable, the token's new machine (a rebuild with the same secret) takes it back.
func boundElsewhere(ctx context.Context, db store.DB, token agents.Token, machine string, now time.Time) (bool, error) {
	if token.ServerID == nil {
		return false, nil
	}
	bound, err := freshServer(ctx, db, *token.ServerID)
	if err != nil || bound == nil {
		return false, err
	}
	return bound.MachineID != nil && *bound.MachineID != machine && !presence.Reclaimable(*bound, now), nil
}

// speaksFor: a token older than the server's silence belongs to another live machine, so it
// never takes one with a token of its own.
func speaksFor(ctx context.Context, db store.DB, server servers.Server, token agents.Token, now time.Time) (bool, error) {
	if token.ServerID != nil && *token.ServerID == server.ID {
		return true, nil
	}
	var others int64
	err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM agent_tokens WHERE server_id = $1 AND revoked_at IS NULL AND id <> $2",
		server.ID, token.ID,
	).Scan(&others)
	if err != nil {
		return false, err
	}
	if others == 0 {
		return true, nil
	}
	return presence.Reclaimable(server, now) &&
		server.LastSeenAt != nil && token.CreatedAt.After(*server.LastSeenAt), nil
}

// releaseMachineID: machine ids are unique, and it now reports as server.
func releaseMachineID(ctx context.Context, db store.DB, machine string, server uuid.UUID, now time.Time) error {
	rows, err := db.Query(ctx,
		"SELECT id, name FROM servers WHERE machine_id = $1 AND id != $2",
		machine, server,
	)
	if err != nil {
		return err
	}
	type other struct {
		id   uuid.UUID
		name string
	}
	var others []other
	for rows.Next() {
		var o other
		if err := rows.Scan(&o.id, &o.name); err != nil {
			rows.Close()
			return err
		}
		others = append(others, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range others {
		has, err := hasServices(ctx, db, o.id)
		if err != nil {
			return err
		}
		if has {
			return &rejected{Reason: "This machine already reports as " + o.name}
		}
		if _, err := db.Exec(ctx, "DELETE FROM placements WHERE server_id = $1", o.id); err != nil {
			return err
		}
		_, err = db.Exec(ctx,
			"UPDATE agent_tokens SET server_id = NULL, updated_at = $1 WHERE server_id = $2",
			now, o.id,
		)
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, "DELETE FROM servers WHERE id = $1", o.id); err != nil {
			return err
		}
	}
	return nil
}

func hasServices(ctx context.Context, db store.DB, server uuid.UUID) (bool, error) {
	var has bool
	err := db.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM service_nodes WHERE server_id = $1)",
		server,
	).Scan(&has)
	return has, err
}

// byMachineID is the server with this machine id; nil when there is none.
func byMachineID(ctx context.Context, db store.DB, machine string) (*servers.Server, error) {
	rows, err := db.Query(ctx, "SELECT id FROM servers WHERE machine_id = $1", machine)
	if err != nil {
		return nil, err
	}
	ids, err := placement.ScanIDs(rows)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return freshServer(ctx, db, ids[0])
}

// freshServer is the server with liveness heard since the last checkpoint, so a live server
// never looks reclaimable; nil when there is none.
func freshServer(ctx context.Context, db store.DB, id uuid.UUID) (*servers.Server, error) {
	server, err := servers.Get(ctx, db, id)
	if err != nil || server == nil {
		return nil, err
	}
	presence.Default.Overlay(server)
	return server, nil
}
