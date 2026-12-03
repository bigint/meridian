// Package join brings a server into Meridian: a one-use join token, the
// server's row with its place on the mesh, its agent token, and the mesh
// every server is told about.
package join

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// TokenTTL is how long a join line works.
	TokenTTL = time.Hour
	// ListenPort is where every server's WireGuard listens.
	ListenPort = 51820
	// MaxNodes is how many container subnets 10.211.0.0/16 holds: 1 to 254.
	MaxNodes = 254
	// MaxServers is how many addresses 10.210.0.0/16 holds, past .0.0.
	MaxServers = 65534
)

// Roles a server may have.
const (
	RoleControl = "control"
	RoleBuilder = "builder"
	RoleNode    = "node"
)

var (
	// ErrGone is a join token that is unknown, used or expired.
	ErrGone = errors.New("join: this join line has been used or has expired; make a new one")
	// ErrTaken is a join that names a machine already joined with a
	// different WireGuard key: the same machine sends the key it kept.
	ErrTaken = errors.New("join: a server with this machine-id already joined with another key; remove it first")
	// ErrFull is a mesh or node range with no free index left.
	ErrFull = errors.New("join: Meridian has no room for another server of this kind")
	// ErrNotFound is a server that doesn't exist or was deleted.
	ErrNotFound = errors.New("join: no such server")
)

// Address is the mesh address of server index n: 10.210.<n/256>.<n%256>.
func Address(n int64) string { return fmt.Sprintf("10.210.%d.%d", n/256, n%256) }

// Subnet is node index k's container subnet: 10.211.<k>.0/24.
func Subnet(k int64) string { return fmt.Sprintf("10.211.%d.0/24", k) }

// ValidRoles says what is wrong with roles, or nil: at least one, each of
// control, builder or node, none twice.
func ValidRoles(roles []string) error {
	if len(roles) == 0 {
		return errors.New("pick at least one role")
	}
	seen := map[string]bool{}
	for _, r := range roles {
		switch r {
		case RoleControl, RoleBuilder, RoleNode:
		default:
			return fmt.Errorf("%q isn't a role: use control, builder or node", r)
		}
		if seen[r] {
			return fmt.Errorf("%s is listed twice", r)
		}
		seen[r] = true
	}
	return nil
}

// ValidAddedRoles is ValidRoles for a server added from Meridian's pages: it
// is a builder, a node or both. The control server runs Meridian itself, so
// it is set up on its host with install.sh --role control, never added here.
func ValidAddedRoles(roles []string) error {
	for _, r := range roles {
		if r != RoleBuilder && r != RoleNode {
			return fmt.Errorf("%q isn't a role here: use builder or node", r)
		}
	}
	return ValidRoles(roles)
}

// CreateToken makes a one-use join token for a server with roles. Only its
// digest is stored.
func CreateToken(ctx context.Context, st *store.Store, roles []string, now time.Time) (string, error) {
	if err := ValidRoles(roles); err != nil {
		return "", err
	}
	token, err := agents.New()
	if err != nil {
		return "", err
	}
	token = agents.Prefix + "join_" + strings.TrimPrefix(token, agents.Prefix)
	err = st.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := db.New(tx).CreateJoinToken(ctx, db.CreateJoinTokenParams{
			Digest: agents.Digest(token), Roles: store.Strings(slices.Clone(roles)),
			ExpiresAt: store.Time{Time: now.Add(TokenTTL)}, CreatedAt: store.Time{Time: now},
		})
		return err
	})
	return token, err
}

// Join uses req's token once to add the server, or to update it when its
// machine joined before. It gets the lowest free mesh index, and the lowest
// free node index when it is a node, and a new agent token of its own.
func Join(ctx context.Context, st *store.Store, req nodeapi.JoinRequest, now time.Time) (nodeapi.JoinResult, error) {
	var res nodeapi.JoinResult
	ts := store.Time{Time: now}
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		tok, err := q.GetJoinToken(ctx, agents.Digest(req.Token))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrGone
		} else if err != nil {
			return err
		}
		if tok.UsedAt.Valid || !now.Before(tok.ExpiresAt.Time) {
			return ErrGone
		}
		roles := []string(tok.Roles)
		isNode := slices.Contains(roles, RoleNode)
		host := strings.TrimSpace(req.Hostname)
		if host == "" {
			host = "server"
		}

		existing, err := q.GetServerByMachineID(ctx, sql.NullString{String: req.MachineID, Valid: req.MachineID != ""})
		found := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		meshIdx, nodeIdx := sql.NullInt64{}, sql.NullInt64{}
		switch {
		case found && existing.DeletedAt.Valid:
			// A removed server joins again as new: its old indexes may
			// belong to someone else by now.
		case found:
			// Only the machine itself may take its row back, and it proves
			// that with the WireGuard key it kept on disk. A machine-id alone
			// is the client's word.
			if !existing.WgPublicKey.Valid || existing.WgPublicKey.String != req.WGPublicKey {
				return ErrTaken
			}
			meshIdx, nodeIdx = existing.MeshIndex, existing.NodeIndex
		}
		if !meshIdx.Valid {
			used, err := q.UsedMeshIndexes(ctx)
			if err != nil {
				return err
			}
			n, ok := lowestFree(used, MaxServers)
			if !ok {
				return ErrFull
			}
			meshIdx = sql.NullInt64{Int64: n, Valid: true}
		}
		switch {
		case !isNode:
			nodeIdx = sql.NullInt64{}
		case !nodeIdx.Valid:
			used, err := q.UsedNodeIndexes(ctx)
			if err != nil {
				return err
			}
			k, ok := lowestFree(used, MaxNodes)
			if !ok {
				return ErrFull
			}
			nodeIdx = sql.NullInt64{Int64: k, Valid: true}
		}
		ip := sql.NullString{String: req.PublicIP, Valid: req.PublicIP != ""}
		key := sql.NullString{String: req.WGPublicKey, Valid: req.WGPublicKey != ""}
		var id int64
		if found {
			id = existing.ID
			err = q.UpdateJoinedServer(ctx, db.UpdateJoinedServerParams{
				Name: host, Hostname: host, Roles: store.Strings(roles), PublicIp: ip, WgPublicKey: key,
				MeshIndex: meshIdx, NodeIndex: nodeIdx, UpdatedAt: ts, ID: id,
			})
			if err == nil {
				// The old agent tokens die with the old install.
				err = q.RevokeServerTokens(ctx, db.RevokeServerTokensParams{RevokedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ServerID: sql.NullInt64{Int64: id, Valid: true}})
			}
		} else {
			var row db.Server
			row, err = q.CreateJoinedServer(ctx, db.CreateJoinedServerParams{
				Name: host, Hostname: host, MachineID: sql.NullString{String: req.MachineID, Valid: req.MachineID != ""},
				Roles: store.Strings(roles), PublicIp: ip, MeshIndex: meshIdx, NodeIndex: nodeIdx, WgPublicKey: key,
				CreatedAt: ts, UpdatedAt: ts,
			})
			id = row.ID
		}
		if err != nil {
			return fmt.Errorf("join: save server: %w", err)
		}
		if n, err := q.UseJoinToken(ctx, db.UseJoinTokenParams{UsedAt: store.NullTime{Time: ts, Valid: true}, ServerID: sql.NullInt64{Int64: id, Valid: true}, ID: tok.ID}); err != nil {
			return err
		} else if n == 0 {
			return ErrGone
		}
		agentRow, agentToken, err := agents.Create(ctx, q, host, false, now)
		if err != nil {
			return err
		}
		if err := q.BindAgentToken(ctx, db.BindAgentTokenParams{ServerID: sql.NullInt64{Int64: id, Valid: true}, UpdatedAt: ts, ID: agentRow.ID}); err != nil {
			return err
		}
		res = nodeapi.JoinResult{ServerID: id, AgentToken: agentToken, Roles: roles, MeshAddress: Address(meshIdx.Int64)}
		if nodeIdx.Valid {
			res.Subnet = Subnet(nodeIdx.Int64)
		}
		return events.Record(ctx, q, events.Event{
			Action: "server.joined", Subject: &events.Subject{Type: "Server", ID: id},
			Details: store.Details{"summary": host + " joined as " + strings.Join(roles, ", ")}, At: now,
		})
	})
	return res, err
}

// lowestFree is the lowest index from 1 to max that used lacks.
func lowestFree(used []sql.NullInt64, max int64) (int64, bool) {
	taken := map[int64]bool{}
	for _, u := range used {
		taken[u.Int64] = true
	}
	for n := int64(1); n <= max; n++ {
		if !taken[n] {
			return n, true
		}
	}
	return 0, false
}

// removedBuilder is the error of a build whose builder was deleted, and its
// log's last line.
const removedBuilder = "The builder was removed."

// Delete takes a server out: it leaves the mesh, gives up its indexes, its
// agent tokens stop working, and the builds it claimed fail.
func Delete(ctx context.Context, st *store.Store, id int64, now time.Time) error {
	ts := store.Time{Time: now}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		srv, err := q.GetServer(ctx, id)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && srv.DeletedAt.Valid) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.SoftDeleteServer(ctx, db.SoftDeleteServerParams{DeletedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ID: id}); err != nil {
			return err
		}
		// Its builds in progress fail; their services' active deployments
		// keep serving.
		if _, err := q.FailServerBuilds(ctx, db.FailServerBuildsParams{
			Error: sql.NullString{String: removedBuilder, Valid: true}, Line: removedBuilder + "\n",
			Now: store.NullTime{Time: ts, Valid: true}, ServerID: sql.NullInt64{Int64: id, Valid: true},
		}); err != nil {
			return err
		}
		return q.RevokeServerTokens(ctx, db.RevokeServerTokensParams{RevokedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ServerID: sql.NullInt64{Int64: id, Valid: true}})
	})
}

// Mesh is server id's place on the mesh: its address, its container subnet
// when it is a node, and every other live server with a key as a peer, in
// server order.
func Mesh(ctx context.Context, st *store.Store, id int64) (nodeapi.Mesh, error) {
	q := db.New(st.ReadDB())
	self, err := q.GetServer(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (self.DeletedAt.Valid || !self.MeshIndex.Valid)) {
		return nodeapi.Mesh{}, ErrNotFound
	} else if err != nil {
		return nodeapi.Mesh{}, err
	}
	m := nodeapi.Mesh{Address: Address(self.MeshIndex.Int64) + "/16", ListenPort: ListenPort, Peers: []nodeapi.Peer{}}
	if self.NodeIndex.Valid {
		m.Subnet = Subnet(self.NodeIndex.Int64)
	}
	servers, err := q.ListLiveServers(ctx)
	if err != nil {
		return nodeapi.Mesh{}, err
	}
	for _, s := range servers {
		if s.ID == id || !s.MeshIndex.Valid || !s.WgPublicKey.Valid {
			continue
		}
		p := nodeapi.Peer{PublicKey: s.WgPublicKey.String, AllowedIPs: []string{Address(s.MeshIndex.Int64) + "/32"}}
		if s.PublicIp.Valid {
			p.Endpoint = fmt.Sprintf("%s:%d", s.PublicIp.String, ListenPort)
		}
		if s.NodeIndex.Valid {
			p.AllowedIPs = append(p.AllowedIPs, Subnet(s.NodeIndex.Int64))
		}
		m.Peers = append(m.Peers, p)
	}
	return m, nil
}
