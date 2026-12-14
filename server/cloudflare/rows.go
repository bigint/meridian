package cloudflare

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// Tunnel is the fleet's tunnel as Meridian keeps it.
type Tunnel struct {
	AccountID string
	// Chosen before Cloudflare makes it, so a crashed pass finds it by name.
	Name        string
	TunnelID    *string
	Status      *string
	Connections int64
	Error       *string
	CheckedAt   *time.Time
	UpdatedAt   time.Time
	// Sealed.
	Token []byte
}

type reportedConnector struct {
	ServerID  uuid.UUID
	Live      bool
	TokenHash string
}

// connectorReport is a live node's name, and when it last reported its connectors (nil if never).
type connectorReport struct {
	Name       string
	ReportedAt *time.Time
}

// DNSRecord is a record Meridian made at Cloudflare.
type DNSRecord struct {
	ID        uuid.UUID
	ZoneID    string
	Name      string
	RecordID  string
	Content   string
	ServiceID *uuid.UUID
}

type serviceDomain struct {
	ServiceID uuid.UUID
	Name      string
}

// OwnedDomain is a domain with its service and project.
type OwnedDomain struct {
	Name        string
	ServiceID   uuid.UUID
	ServiceName string
	ProjectID   uuid.UUID
	ProjectName string
}

const tunnelColumns = `account_id, name, tunnel_id, status, connections, error, checked_at, updated_at,
                token`

func scanTunnel(row pgx.Row) (*Tunnel, error) {
	var t Tunnel
	err := row.Scan(&t.AccountID, &t.Name, &t.TunnelID, &t.Status, &t.Connections, &t.Error,
		&t.CheckedAt, &t.UpdatedAt, &t.Token)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// account is the tunnel's account; "" before a token is kept.
func account(ctx context.Context, db store.DB) (string, error) {
	var account string
	err := db.QueryRow(ctx, "SELECT account_id FROM cloudflare WHERE id = 1").Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return account, err
}

func putAccount(ctx context.Context, db store.DB, accountID string, now time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO cloudflare (id, account_id, updated_at) VALUES (1, $1, $2)
         ON CONFLICT (id) DO UPDATE SET account_id = excluded.account_id, updated_at = excluded.updated_at`,
		accountID, now)
	return err
}

// SavedTunnel is the tunnel Meridian keeps; nil when there is none.
func SavedTunnel(ctx context.Context, db store.DB) (*Tunnel, error) {
	t, err := scanTunnel(db.QueryRow(ctx, "SELECT "+tunnelColumns+"\n         FROM tunnel"))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return t, err
}

func insertTunnel(ctx context.Context, db store.DB, accountID string, name string, now time.Time) (*Tunnel, error) {
	return scanTunnel(db.QueryRow(ctx,
		`INSERT INTO tunnel (account_id, name, created_at, updated_at)
         VALUES ($1, $2, $3, $3)
         RETURNING account_id, name, tunnel_id, status, connections, error, checked_at,
           updated_at, token`,
		accountID, name, now))
}

// setTunnelMade is the only write that moves `updated_at`, so that is when the token was
// last set.
func setTunnelMade(ctx context.Context, db store.DB, tunnelID *string, token []byte, now time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE tunnel SET tunnel_id = $1, token = $2, error = NULL, updated_at = $3",
		tunnelID, token, now)
	return err
}

// rotationDue: a removed node had a token and could serve its tunnel's traffic, so the
// token must change.
func rotationDue(ctx context.Context, db store.DB) (bool, error) {
	var due bool
	err := db.QueryRow(ctx,
		`SELECT EXISTS (
           SELECT 1 FROM servers, tunnel
           WHERE tunnel.token IS NOT NULL
             AND servers.roles @> '["node"]'
             AND (servers.deleted_at > tunnel.updated_at
                  OR EXISTS (SELECT 1 FROM agent_tokens
                             WHERE agent_tokens.server_id = servers.id
                               AND agent_tokens.revoked_at > tunnel.updated_at))
         )`).Scan(&due)
	return due, err
}

// reportedConnectors is every reported connector, by its client id.
func reportedConnectors(ctx context.Context, db store.DB) (map[string]reportedConnector, error) {
	rows, err := db.Query(ctx,
		`SELECT tunnel_connectors.client_id, tunnel_connectors.server_id,
                servers.deleted_at IS NULL AND servers.node_index IS NOT NULL,
                tunnel_connectors.token_hash
         FROM tunnel_connectors JOIN servers ON servers.id = tunnel_connectors.server_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]reportedConnector{}
	for rows.Next() {
		var clientID string
		var c reportedConnector
		if err := rows.Scan(&clientID, &c.ServerID, &c.Live, &c.TokenHash); err != nil {
			return nil, err
		}
		out[clientID] = c
	}
	return out, rows.Err()
}

func connectorReports(ctx context.Context, db store.DB) ([]connectorReport, error) {
	rows, err := db.Query(ctx,
		`SELECT servers.name, tunnel_reports.reported_at
         FROM servers LEFT JOIN tunnel_reports ON tunnel_reports.server_id = servers.id
         WHERE servers.deleted_at IS NULL AND servers.node_index IS NOT NULL
         ORDER BY servers.name, servers.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []connectorReport{}
	for rows.Next() {
		var r connectorReport
		if err := rows.Scan(&r.Name, &r.ReportedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func setTunnelStatus(ctx context.Context, db store.DB, status *string, connections int64, errorText *string, checkedAt time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE tunnel SET status = $1, connections = $2, error = $3, checked_at = $4",
		status, connections, errorText, checkedAt)
	return err
}

func deleteTunnelRow(ctx context.Context, db store.DB) error {
	_, err := db.Exec(ctx, "DELETE FROM tunnel")
	return err
}

// DNSRecords is every record Meridian made, by name.
func DNSRecords(ctx context.Context, db store.DB) ([]DNSRecord, error) {
	rows, err := db.Query(ctx,
		"SELECT id, zone_id, name, record_id, content, service_id FROM dns_records ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DNSRecord{}
	for rows.Next() {
		var r DNSRecord
		if err := rows.Scan(&r.ID, &r.ZoneID, &r.Name, &r.RecordID, &r.Content, &r.ServiceID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// madeRecord is a record to save once Cloudflare has made it.
type madeRecord struct {
	ZoneID    string
	Name      string
	RecordID  string
	Content   string
	ServiceID uuid.UUID
}

// putDNSRecord keeps a service deleted since the pass read it as none, so the next pass
// deletes the record.
func putDNSRecord(ctx context.Context, db store.DB, record madeRecord) error {
	_, err := db.Exec(ctx,
		`INSERT INTO dns_records (zone_id, name, record_id, content, service_id)
         VALUES ($1, $2, $3, $4, (SELECT id FROM services WHERE id = $5))
         ON CONFLICT (zone_id, name) DO UPDATE SET record_id = excluded.record_id,
           content = excluded.content, service_id = excluded.service_id`,
		record.ZoneID, record.Name, record.RecordID, record.Content, record.ServiceID)
	return err
}

func deleteDNSRecord(ctx context.Context, db store.DB, id uuid.UUID) error {
	_, err := db.Exec(ctx, "DELETE FROM dns_records WHERE id = $1", id)
	return err
}

func serviceDomains(ctx context.Context, db store.DB) ([]serviceDomain, error) {
	rows, err := db.Query(ctx, "SELECT service_id, name FROM service_domains ORDER BY service_id, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []serviceDomain{}
	for rows.Next() {
		var d serviceDomain
		if err := rows.Scan(&d.ServiceID, &d.Name); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// OwnedDomains is every service's domain, by name.
func OwnedDomains(ctx context.Context, db store.DB) ([]OwnedDomain, error) {
	rows, err := db.Query(ctx,
		`SELECT service_domains.name, services.id AS service_id, services.name AS service_name,
                projects.id AS project_id, projects.name AS project_name
         FROM service_domains
         JOIN services ON services.id = service_domains.service_id
         JOIN projects ON projects.id = services.project_id
         ORDER BY service_domains.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OwnedDomain{}
	for rows.Next() {
		var d OwnedDomain
		if err := rows.Scan(&d.Name, &d.ServiceID, &d.ServiceName, &d.ProjectID, &d.ProjectName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// savedStatus is what the leader's last pass found; nothing before the first.
func savedStatus(ctx context.Context, db store.DB) (Status, error) {
	var status Status
	err := db.QueryRow(ctx, "SELECT status FROM cloudflare_status").Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return status, nil
}

func putStatus(ctx context.Context, db store.DB, status Status) error {
	_, err := db.Exec(ctx,
		`INSERT INTO cloudflare_status (status) VALUES ($1)
         ON CONFLICT (id) DO UPDATE SET status = excluded.status`,
		status)
	return err
}
