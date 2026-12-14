// Package edge is Meridian's own edge: the edge address every domain points at, the edges that
// answer DNS for it, and which edges take public traffic.
package edge

import (
	"cmp"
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
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// Settings is the single row of the edge table; zero before it is saved.
type Settings struct {
	// Such as edge.example.com; "" while none is set.
	Address string
}

// Load is the edge settings, zero when none are saved.
func Load(ctx context.Context, db store.DB) (Settings, error) {
	var s Settings
	var address *string
	err := db.QueryRow(ctx, "SELECT address FROM edge WHERE id = 1").Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read the edge settings: %w", err)
	}
	if address != nil {
		s.Address = *address
	}
	return s, nil
}

// SaveAddress sets the edge address, already normalised.
func SaveAddress(ctx context.Context, db store.DB, address string, now time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO edge (id, address, updated_at) VALUES (1, $1, $2)
         ON CONFLICT (id) DO UPDATE SET address = excluded.address, updated_at = excluded.updated_at`,
		address, now)
	if err != nil {
		return fmt.Errorf("save the edge address: %w", err)
	}
	return nil
}

// NS is one nameserver of the edge address.
type NS struct {
	// Such as ns1.edge.example.com.
	Name   string
	Server uuid.UUID
	IPv4   netip.Addr
	IPv6   *netip.Addr
}

// Nameservers is the edge address's nameservers, ns1 first: numbered by when each became one, ties
// by id. Servers deleted or without a public IPv4 are left out, and there are none while no edge
// address is set.
func Nameservers(all []servers.Server, address string) []NS {
	if address == "" {
		return nil
	}
	picked := []servers.Server{}
	for _, s := range all {
		if s.DeletedAt != nil || !s.Nameserver || s.PublicIPv4 == nil {
			continue
		}
		picked = append(picked, s)
	}
	slices.SortFunc(picked, func(a, b servers.Server) int {
		if c := compareSince(a.NameserverSince, b.NameserverSince); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	out := make([]NS, 0, len(picked))
	for i, s := range picked {
		out = append(out, NS{
			Name:   fmt.Sprintf("ns%d.%s", i+1, address),
			Server: s.ID,
			IPv4:   *s.PublicIPv4,
			IPv6:   s.PublicIPv6,
		})
	}
	return out
}

// compareSince puts a nil time last.
func compareSince(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(a.UnixNano(), b.UnixNano())
}

// nonPublic is every range a visitor can't reach a server at.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/3"),
	netip.MustParsePrefix("::/8"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// PublicAddress parses an address visitors can reach: not private, shared, loopback, link-local,
// multicast or unspecified.
func PublicAddress(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	for _, p := range nonPublic {
		if p.Contains(addr) {
			return netip.Addr{}, false
		}
	}
	return addr, true
}

// LoadProbes is every edge's latest probe of every other.
func LoadProbes(ctx context.Context, db store.DB) ([]Probe, error) {
	rows, err := db.Query(ctx, "SELECT prober, target, failures, reported_at FROM edge_probes")
	if err != nil {
		return nil, fmt.Errorf("read the edge probes: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Probe, error) {
		var p Probe
		err := row.Scan(&p.Prober, &p.Target, &p.Failures, &p.ReportedAt)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the edge probes: %w", err)
	}
	return out, nil
}

// LoadCertificates is every issued certificate, by name, with its serial: what edges serve.
func LoadCertificates(ctx context.Context, db store.DB) ([]proto.CertRef, error) {
	rows, err := db.Query(ctx,
		"SELECT name, serial FROM certificates WHERE chain_pem IS NOT NULL AND not_after > now() ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("read the certificates: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (proto.CertRef, error) {
		var c proto.CertRef
		err := row.Scan(&c.Name, &c.Serial)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the certificates: %w", err)
	}
	return out, nil
}
