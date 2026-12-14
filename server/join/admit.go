package join

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// admit lets a server in with a join token. A machine id is only the client's word, so a rejoin
// keeps its node index only with the same key.
func admit(ctx context.Context, st *store.Store, request proto.JoinRequest, now time.Time) (proto.JoinResult, error) {
	checked, err := checkIdentity(request.Identity)
	if err != nil {
		return proto.JoinResult{}, err
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	defer tx.Rollback(ctx)
	digest := agents.Digest(request.Token)
	var tokenID uuid.UUID
	var roles []servers.Role
	var expiresAt time.Time
	var usedAt *time.Time
	err = tx.QueryRow(ctx,
		"SELECT id, roles, expires_at, used_at FROM join_tokens WHERE digest = $1", digest).
		Scan(&tokenID, &roles, &expiresAt, &usedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return proto.JoinResult{}, errGone
	}
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	if usedAt != nil || !now.Before(expiresAt) {
		return proto.JoinResult{}, errGone
	}
	isNode := slices.Contains(roles, servers.RoleNode)
	host := strings.TrimSpace(request.Hostname)
	machineID := request.MachineID

	existing, former, err := rejoining(ctx, tx, machineID, checked.Key)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	if existing != nil {
		presence.Default.Overlay(existing)
	}
	if err := takenElsewhere(ctx, tx, existing, checked.Key); err != nil {
		return proto.JoinResult{}, err
	}
	var except *uuid.UUID
	if existing != nil {
		except = &existing.ID
	}
	others, err := others(ctx, tx, except)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	err = onTheNetwork(checked.PrivateAddress, serves(roles), true, others)
	if err != nil {
		return proto.JoinResult{}, err
	}
	nodeIndex, err := place(ctx, tx, existing, former, checked.Key, isNode, now)
	if err != nil {
		return proto.JoinResult{}, err
	}
	var privateAddress *string
	if checked.PrivateAddress != nil {
		text := checked.PrivateAddress.String()
		privateAddress = &text
	}
	server := joined{
		Host:           host,
		MachineID:      machineID,
		Roles:          roles,
		Key:            checked.Key,
		PrivateAddress: privateAddress,
		PrivateName:    checked.PrivateName,
		NodeIndex:      nodeIndex,
	}
	id, err := save(ctx, tx, except, server, now)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	used, err := tx.Exec(ctx,
		"UPDATE join_tokens SET used_at = $1 WHERE id = $2 AND used_at IS NULL", now, tokenID)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	if used.RowsAffected() == 0 {
		return proto.JoinResult{}, errGone
	}
	agent, agentToken, err := agents.Create(ctx, tx, now)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	_, err = tx.Exec(ctx,
		"UPDATE agent_tokens SET server_id = $1, updated_at = $2 WHERE id = $3",
		id, now, agent.ID)
	if err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return proto.JoinResult{}, fmt.Errorf("join: %w", err)
	}
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.String())
	}
	var subnet *string
	if nodeIndex != nil {
		text := Subnet(*nodeIndex)
		subnet = &text
	}
	return proto.JoinResult{
		ServerID:   id,
		AgentToken: agentToken,
		Roles:      names,
		Subnet:     subnet,
	}, nil
}

// identity is a server's key, private address and private name, as checked.
type identity struct {
	Key            string
	PrivateAddress *netip.Addr
	PrivateName    *string
}

func checkIdentity(sent proto.Identity) (identity, error) {
	key, ok := proto.Key(sent.Key)
	if !ok {
		return identity{}, invalid(
			"identity.key must be the SHA-256, in hex, of a secret this server keeps")
	}
	checked := identity{Key: key}
	if sent.PrivateAddress != nil {
		ip, ok := proto.PrivateAddress(*sent.PrivateAddress)
		if !ok {
			return identity{}, invalid(
				"identity.private_address must be this server's address on your private network, outside 10.0.0.0/8")
		}
		checked.PrivateAddress = &ip
	}
	if sent.PrivateName != nil {
		name, ok := proto.PrivateName(*sent.PrivateName)
		if !ok || checked.PrivateAddress == nil {
			return identity{}, invalid(
				"identity.private_name must be the host name private_address was looked up by")
		}
		checked.PrivateName = &name
	}
	return checked, nil
}

func serves(roles []servers.Role) bool {
	return slices.Contains(roles, servers.RoleBuilder) || slices.Contains(roles, servers.RoleNode)
}

type other struct {
	Name           string
	Serves         bool
	PrivateAddress *netip.Addr
}

func others(ctx context.Context, db store.DB, except *uuid.UUID) ([]other, error) {
	rows, err := db.Query(ctx,
		"SELECT id, name, roles, private_address FROM servers WHERE deleted_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var others []other
	for rows.Next() {
		var id uuid.UUID
		var name string
		var roles []servers.Role
		var privateAddress *string
		if err := rows.Scan(&id, &name, &roles, &privateAddress); err != nil {
			return nil, err
		}
		if except != nil && id == *except {
			continue
		}
		other := other{Name: name, Serves: serves(roles)}
		if privateAddress != nil {
			if ip, err := netip.ParseAddr(*privateAddress); err == nil && ip.Is4() {
				other.PrivateAddress = &ip
			}
		}
		others = append(others, other)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return others, nil
}

// onTheNetwork: once there are two builders or nodes, each needs a private address. A server
// joining waits for every other to have one; one already joined sets its own first.
func onTheNetwork(address *netip.Addr, serves bool, joining bool, others []other) error {
	if address != nil {
		for _, o := range others {
			if o.PrivateAddress != nil && *o.PrivateAddress == *address {
				return alone(fmt.Sprintf("another server already has the private address %s", *address))
			}
		}
	}
	if !serves {
		return nil
	}
	var serving []other
	for _, o := range others {
		if o.Serves {
			serving = append(serving, o)
		}
	}
	if len(serving) == 0 {
		return nil
	}
	if address == nil {
		return alone("builders and nodes reach one another over a private network of yours: run the installer with --private-address, this server's address on it")
	}
	if joining {
		for _, o := range serving {
			if o.PrivateAddress == nil {
				return alone(fmt.Sprintf("%s has no private address yet: run its installer again with --private-address, its address on the private network, then this one", o.Name))
			}
		}
	}
	return nil
}

type joined struct {
	Host           string
	MachineID      string
	Roles          []servers.Role
	Key            string
	PrivateAddress *string
	PrivateName    *string
	NodeIndex      *int64
}

// takenElsewhere: a copied machine would have two servers claim one identity.
func takenElsewhere(ctx context.Context, db store.DB, existing *servers.Server, key string) error {
	var other uuid.UUID
	err := db.QueryRow(ctx,
		"SELECT id FROM servers WHERE deleted_at IS NULL AND server_key = $1", key).Scan(&other)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	if existing == nil || existing.ID != other {
		return ErrTaken
	}
	return nil
}

// rejoining is the server already joined with this machine id, nil when there is none. A
// removed server's row isn't reused, but its node index (former) may come back, as Docker can't
// move a network.
func rejoining(ctx context.Context, db store.DB, machine string, key string) (*servers.Server, *int64, error) {
	var id uuid.UUID
	var deleted bool
	var serverKey string
	var former *int64
	err := db.QueryRow(ctx,
		`SELECT id, deleted_at IS NOT NULL, server_key, former_node_index
               FROM servers WHERE machine_id = $1`, machine).
		Scan(&id, &deleted, &serverKey, &former)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !deleted {
		server, err := servers.Get(ctx, db, id)
		return server, nil, err
	}
	_, err = db.Exec(ctx,
		"UPDATE servers SET machine_id = NULL, former_node_index = NULL WHERE id = $1", id)
	if err != nil {
		return nil, nil, err
	}
	if serverKey != key {
		former = nil
	}
	return nil, former, nil
}

func place(ctx context.Context, db store.DB, existing *servers.Server, former *int64, key string, isNode bool, now time.Time) (*int64, error) {
	var nodeIndex *int64
	if existing != nil {
		if existing.Key != key {
			return nil, ErrTaken
		}
		if existing.LastSeenAt != nil && !presence.Reclaimable(*existing, now) {
			return nil, errReporting
		}
		nodeIndex = existing.NodeIndex
	}
	if !isNode {
		return nil, nil
	}
	if nodeIndex != nil {
		return nodeIndex, nil
	}
	used, err := usedNodeIndexes(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	if former != nil && !slices.Contains(used, *former) {
		return former, nil
	}
	free, err := lowestFree(used)
	if err != nil {
		return nil, err
	}
	return &free, nil
}

func save(ctx context.Context, db store.DB, existing *uuid.UUID, server joined, at time.Time) (uuid.UUID, error) {
	roles := server.Roles
	if roles == nil {
		roles = []servers.Role{}
	}
	if existing != nil {
		id := *existing
		_, err := db.Exec(ctx,
			`UPDATE servers SET name = $1, hostname = $2, roles = $3, server_key = $4,
               private_address = $5, private_name = $6, node_index = $7, updated_at = $8
             WHERE id = $9`,
			server.Host, server.Host, roles, server.Key, server.PrivateAddress,
			server.PrivateName, server.NodeIndex, at, id)
		if err != nil {
			return uuid.UUID{}, err
		}
		_, err = db.Exec(ctx,
			`UPDATE agent_tokens SET revoked_at = $1, updated_at = $2
             WHERE server_id = $3 AND revoked_at IS NULL`,
			at, at, id)
		if err != nil {
			return uuid.UUID{}, err
		}
		return id, nil
	}
	var id uuid.UUID
	err := db.QueryRow(ctx,
		`INSERT INTO servers (name, hostname, machine_id, roles, server_key, private_address,
           private_name, node_index, labels, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '{}', $9, $10)
         RETURNING id`,
		server.Host, server.Host, server.MachineID, roles, server.Key, server.PrivateAddress,
		server.PrivateName, server.NodeIndex, at, at).Scan(&id)
	return id, err
}

func lowestFree(used []int64) (int64, error) {
	taken := map[int64]bool{}
	for _, k := range used {
		taken[k] = true
	}
	for n := int64(1); n <= maxNodes; n++ {
		if !taken[n] {
			return n, nil
		}
	}
	return 0, ErrFull
}

func usedNodeIndexes(ctx context.Context, db store.DB) ([]int64, error) {
	rows, err := db.Query(ctx,
		"SELECT node_index FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// Enter records a joined server's key, private address and private name, sent on every install.
func Enter(ctx context.Context, st *store.Store, server servers.Server, identity proto.Identity, now time.Time) (proto.Placed, error) {
	checked, err := checkIdentity(identity)
	if err != nil {
		return proto.Placed{}, err
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return proto.Placed{}, fmt.Errorf("join: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := takenElsewhere(ctx, tx, &server, checked.Key); err != nil {
		return proto.Placed{}, err
	}
	var roles []servers.Role
	err = tx.QueryRow(ctx,
		"SELECT roles FROM servers WHERE id = $1 AND deleted_at IS NULL FOR UPDATE", server.ID).
		Scan(&roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return proto.Placed{}, ErrNotFound
	}
	if err != nil {
		return proto.Placed{}, fmt.Errorf("join: %w", err)
	}
	others, err := others(ctx, tx, &server.ID)
	if err != nil {
		return proto.Placed{}, fmt.Errorf("join: %w", err)
	}
	err = onTheNetwork(checked.PrivateAddress, serves(roles), false, others)
	if err != nil {
		return proto.Placed{}, err
	}
	var privateAddress *string
	if checked.PrivateAddress != nil {
		text := checked.PrivateAddress.String()
		privateAddress = &text
	}
	_, err = tx.Exec(ctx,
		`UPDATE servers SET server_key = $1, private_address = $2, private_name = $3, updated_at = $4
         WHERE id = $5 AND (server_key, private_address, private_name) IS DISTINCT FROM ($1, $2, $3)`,
		checked.Key, privateAddress, checked.PrivateName, now, server.ID)
	if err != nil {
		return proto.Placed{}, fmt.Errorf("join: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return proto.Placed{}, fmt.Errorf("join: %w", err)
	}
	var subnet *string
	if server.NodeIndex != nil {
		text := Subnet(*server.NodeIndex)
		subnet = &text
	}
	return proto.Placed{Server: server.ID, Subnet: subnet}, nil
}
