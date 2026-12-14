package world

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/regions"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxConnectors is how many connectors of one tunnel Cloudflare runs at most.
const MaxConnectors = 25

// connectors is the edges that run the tunnel's connector: every region's first edge, then
// every region's second, and so on, by id inside a region, up to the limit. Edges with no region
// come last.
func connectors(nodes []servers.Server) []uuid.UUID {
	groups := make([][]uuid.UUID, len(regions.All))
	var rest []uuid.UUID
	for _, node := range nodes {
		if !node.IsEdge() {
			continue
		}
		group := -1
		if code, ok := node.RegionCode(); ok {
			group = slices.IndexFunc(regions.All, func(r regions.Region) bool { return r.Code == code })
		}
		if group >= 0 {
			groups[group] = append(groups[group], node.ID)
		} else {
			rest = append(rest, node.ID)
		}
	}
	for _, group := range groups {
		slices.SortFunc(group, placement.CompareUUID)
	}
	slices.SortFunc(rest, placement.CompareUUID)
	rounds := 0
	for _, group := range groups {
		rounds = max(rounds, len(group))
	}
	out := []uuid.UUID{}
	for round := range rounds {
		for _, group := range groups {
			if round < len(group) {
				out = append(out, group[round])
			}
		}
	}
	out = append(out, rest...)
	if len(out) > MaxConnectors {
		out = out[:MaxConnectors]
	}
	return out
}

// VaultError is a failure to seal or open the tunnel's token.
func VaultError(err error) error {
	return fmt.Errorf("tunnel token: %w", err)
}

// sealedTunnelToken is the tunnel's token, still sealed, once Cloudflare has made it; nil before.
func sealedTunnelToken(ctx context.Context, db store.DB) ([]byte, error) {
	var sealed []byte
	err := db.QueryRow(ctx,
		"SELECT token FROM tunnel WHERE tunnel_id IS NOT NULL AND token IS NOT NULL").Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return sealed, nil
}

// OpenTunnelToken opens the sealed tunnel token.
func OpenTunnelToken(v *vault.Vault, sealed []byte) (string, error) {
	token, err := v.OpenString(vault.BindingTunnelToken, sealed)
	if err != nil {
		return "", VaultError(err)
	}
	return token, nil
}

// SameConnectors says whether the server's stored connectors are exactly these, so a report of
// them changes no row.
func SameConnectors(ctx context.Context, db store.DB, serverID uuid.UUID, connectors []proto.Connector) (bool, error) {
	rows, err := db.Query(ctx,
		"SELECT client_id, token_hash FROM tunnel_connectors WHERE server_id = $1", serverID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	stored := map[[2]string]bool{}
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return false, err
		}
		stored[pair] = true
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	reported := map[[2]string]bool{}
	for _, c := range connectors {
		reported[[2]string{c.ID, c.TokenHash}] = true
	}
	if len(stored) != len(reported) {
		return false, nil
	}
	for pair := range stored {
		if !reported[pair] {
			return false, nil
		}
	}
	return true, nil
}

// PutConnectors stores the server's connectors; one another node reported becomes this one's.
func PutConnectors(ctx context.Context, db store.DB, serverID uuid.UUID, connectors []proto.Connector, now time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO tunnel_reports (server_id, reported_at) VALUES ($1, $2)
         ON CONFLICT (server_id) DO UPDATE SET reported_at = excluded.reported_at`,
		serverID, now)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, "DELETE FROM tunnel_connectors WHERE server_id = $1", serverID); err != nil {
		return err
	}
	if len(connectors) == 0 {
		return nil
	}
	ids := make([]string, 0, len(connectors))
	hashes := make([]string, 0, len(connectors))
	for _, c := range connectors {
		ids = append(ids, c.ID)
		hashes = append(hashes, c.TokenHash)
	}
	_, err = db.Exec(ctx,
		`INSERT INTO tunnel_connectors (client_id, server_id, token_hash)
         SELECT client_id, $2::UUID, token_hash FROM UNNEST($1::TEXT[], $3::TEXT[]) AS r (client_id, token_hash)
         ON CONFLICT (client_id) DO UPDATE SET server_id = excluded.server_id,
           token_hash = excluded.token_hash`,
		ids, serverID, hashes)
	return err
}
