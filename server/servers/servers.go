package servers

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Labels = map[string]string

// Role is a part a server plays.
type Role string

const (
	RoleControl Role = "control"
	RoleBuilder Role = "builder"
	RoleNode    Role = "node"
)

func (r Role) String() string {
	return string(r)
}

// ParseRole reads a role's word; false for any other word.
func ParseRole(word string) (Role, bool) {
	switch role := Role(word); role {
	case RoleControl, RoleBuilder, RoleNode:
		return role, true
	}
	return "", false
}

func (r *Role) UnmarshalText(text []byte) error {
	role, ok := ParseRole(string(text))
	if !ok {
		return fmt.Errorf("unknown server role %q", text)
	}
	*r = role
	return nil
}

type Server struct {
	ID           uuid.UUID
	MachineID    *string
	Name         string
	Hostname     string
	Labels       Labels
	Latitude     *float64
	Longitude    *float64
	AgentVersion *string
	LastSeenAt   *time.Time
	NodeSeenAt   *time.Time
	Roles        []Role
	NodeIndex    *int64
	// Proves a rejoining server is the same machine.
	Key            string
	PrivateAddress *string
	// The host name the installer looked PrivateAddress up by.
	PrivateName  *string
	ProxyAddress *string
	MemoryFree   *int64
	// The root filesystem, as the agent last said: used bytes and bytes free to use.
	DiskUsed      *int64
	DiskFree      *int64
	CollectHealth jsontext.Value
	// Takes public traffic: in the edge address's DNS answers while it is healthy, and gets the
	// public routes.
	Edge bool
	// The addresses visitors reach it at, which differ from the host's own behind 1:1 NAT; an edge
	// without an IPv4 one takes no public traffic.
	PublicIPv4 *netip.Addr
	PublicIPv6 *netip.Addr
	// Answers DNS for the edge address, numbered by when it started.
	Nameserver      bool
	NameserverSince *time.Time
	// Holds units but runs none, as the node last said.
	Held bool
	// How many builds it runs at once, when a builder.
	BuildConcurrency int32
	// A code from regions, set from the UI; none until a user or its place sets one.
	Region    *string
	DeletedAt *time.Time
}

func (s *Server) HasRole(role Role) bool {
	return slices.Contains(s.Roles, role)
}

func (s *Server) IsLiveNode() bool {
	return s.DeletedAt == nil && s.NodeIndex != nil
}

// PrivateIPv4 is the private address, when it is an IPv4 address.
func (s *Server) PrivateIPv4() (netip.Addr, bool) {
	if s.PrivateAddress == nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(*s.PrivateAddress)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, false
	}
	return addr, true
}

func (s *Server) ShortName() string {
	return ShortName(s.Name)
}

func (s *Server) IsEdge() bool {
	return s.IsLiveNode() && s.Edge
}

func (s *Server) RegionCode() (string, bool) {
	if s.Region == nil {
		return "", false
	}
	return *s.Region, true
}

func ShortName(name string) string {
	if _, err := netip.ParseAddr(name); err == nil {
		return name
	}
	short, _, _ := strings.Cut(name, ".")
	return short
}

const columns = `id, machine_id, name, hostname, labels, latitude, longitude, agent_version, last_seen_at,
         node_seen_at, roles, node_index, server_key, private_address, private_name,
         proxy_address, memory_free, disk_used, disk_free, collect_health, edge, build_concurrency,
         region, public_ipv4, public_ipv6, nameserver, nameserver_since, held, deleted_at`

func scan(rows pgx.Rows) ([]Server, error) {
	defer rows.Close()
	out := []Server{}
	for rows.Next() {
		var s Server
		var collect []byte
		err := rows.Scan(&s.ID, &s.MachineID, &s.Name, &s.Hostname, &s.Labels, &s.Latitude,
			&s.Longitude, &s.AgentVersion, &s.LastSeenAt, &s.NodeSeenAt, &s.Roles, &s.NodeIndex,
			&s.Key, &s.PrivateAddress, &s.PrivateName, &s.ProxyAddress, &s.MemoryFree,
			&s.DiskUsed, &s.DiskFree, &collect, &s.Edge, &s.BuildConcurrency, &s.Region, &s.PublicIPv4, &s.PublicIPv6, &s.Nameserver,
			&s.NameserverSince, &s.Held, &s.DeletedAt)
		if err != nil {
			return nil, err
		}
		s.CollectHealth = jsontext.Value(collect)
		out = append(out, s)
	}
	return out, rows.Err()
}

// Get is the server with this id, deleted or not; nil when there is none.
func Get(ctx context.Context, db store.DB, id uuid.UUID) (*Server, error) {
	rows, err := db.Query(ctx, "SELECT "+columns+" FROM servers WHERE id = $1", id)
	if err != nil {
		return nil, err
	}
	servers, err := scan(rows)
	if err != nil || len(servers) == 0 {
		return nil, err
	}
	return &servers[0], nil
}

func LiveNodes(ctx context.Context, db store.DB) ([]Server, error) {
	rows, err := db.Query(ctx,
		"SELECT "+columns+" FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// AliveIn is the servers not deleted among these, or all of them when ids is nil.
func AliveIn(ctx context.Context, db store.DB, ids []uuid.UUID) ([]Server, error) {
	rows, err := db.Query(ctx,
		"SELECT "+columns+` FROM servers WHERE deleted_at IS NULL
           AND ($1::uuid[] IS NULL OR id = ANY($1))
         ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}
