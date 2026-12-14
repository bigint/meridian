package desired

import (
	"context"
	"encoding/hex"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

func noteServer(ctx context.Context, tx store.Tx, server servers.Server, proxy *string) (bool, error) {
	if proxy == nil {
		return false, nil
	}
	tag, err := tx.Exec(ctx,
		"UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1",
		*proxy, server.ID,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// notesChange says whether noteServer would write something.
func notesChange(server servers.Server, proxy *string) bool {
	if proxy == nil {
		return false
	}
	return server.ProxyAddress == nil || *server.ProxyAddress != *proxy
}

func proxyAddress(server servers.Server, reported *string) *string {
	if reported == nil {
		return nil
	}
	addr, err := netip.ParseAddrPort(*reported)
	if err != nil {
		return nil
	}
	onSubnet := server.NodeIndex != nil && contains(join.Subnet(*server.NodeIndex), addr.Addr())
	if !onSubnet || addr.Port() != proto.ProxyPeerPort {
		return nil
	}
	text := addr.String()
	return &text
}

// connectors is the well-formed connectors reported, each once, with lower-case ids.
func connectors(reported []proto.Connector) []proto.Connector {
	seen := map[string]bool{}
	out := []proto.Connector{}
	for _, c := range reported {
		if len(c.ID) != 36 || uuid.Validate(c.ID) != nil || !isSHA256(c.TokenHash) {
			continue
		}
		id := strings.ToLower(c.ID)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, proto.Connector{ID: id, TokenHash: c.TokenHash})
	}
	return out
}

// isSHA256 says whether hash is a SHA-256 in lower-case hex.
func isSHA256(hash string) bool {
	_, err := hex.DecodeString(hash)
	return err == nil && len(hash) == 64 && strings.ToLower(hash) == hash
}

func unitAddress(server servers.Server, reported *string) *string {
	if reported == nil {
		return nil
	}
	ip, err := netip.ParseAddr(*reported)
	if err != nil {
		return nil
	}
	if server.NodeIndex == nil || !contains(join.Subnet(*server.NodeIndex), ip) {
		return nil
	}
	text := ip.String()
	return &text
}
