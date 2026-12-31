package notify

// Problems with the whole install, emailed to every Owner: no edge is reachable, GitHub
// refuses the App's key, a server's disk is nearly full, or a certificate is about to expire. No
// switch: they go whenever email is set. Each problem told is a row of `alerts` while it lasts, so
// it is told once.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/store"
)

// A disk this full opens an alert, and it stays open until the disk is below diskClear.
const diskFull = 90
const diskClear = 85

// Renewed 30 days before it expires, so one this near its end has failed to for weeks.
const expiresSoon = 7 * 24 * time.Hour

type problem struct {
	Key     string
	Subject string
	Body    string
}

// AlertOwners emails Owners each problem that opened since the last time, and closes the alerts
// of problems that are gone. It waits for email to be set: problems that open while it isn't are
// told once it is.
func (n *Notifier) AlertOwners(ctx context.Context) error {
	channel, err := LoadEmail(ctx, n.Store.Read())
	if err != nil {
		return err
	}
	if channel == nil {
		return nil
	}
	rows, err := n.Store.Read().Query(ctx, "SELECT key FROM alerts")
	if err != nil {
		return storeError(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return storeError(err)
	}
	open := map[string]bool{}
	for _, key := range keys {
		open[key] = true
	}
	site := n.Config.Site()
	var now []problem
	// Open alerts that can't be judged this time, such as GitHub out of reach, stay as they are.
	keep := map[string]bool{}
	if err := n.edges(ctx, site, &now); err != nil {
		return storeError(err)
	}
	n.github(ctx, site, open, &now, keep)
	if err := n.disks(ctx, site, open, &now); err != nil {
		return storeError(err)
	}
	if err := n.certificates(ctx, site, &now); err != nil {
		return storeError(err)
	}

	password, err := channel.Secret(n.Vault)
	if err != nil {
		return err
	}
	rows, err = n.Store.Read().Query(ctx,
		"SELECT email_address FROM users WHERE role = 'owner' ORDER BY created_at")
	if err != nil {
		return storeError(err)
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return storeError(err)
	}
	for _, problem := range now {
		if open[problem.Key] {
			continue
		}
		body := fmt.Sprintf("%s\n\n--\nYou get this because you're an Owner of Meridian at %s. "+
			"Owners get these whenever email is set.\n", problem.Body, site)
		err := tellOwners(ctx, n.Store, problem, owners, func(to string) error {
			return Deliver(ctx, channel.Settings, password, to, problem.Subject, body)
		})
		if err != nil {
			return storeError(err)
		}
	}
	still := []string{}
	for _, p := range now {
		still = append(still, p.Key)
	}
	for key := range keep {
		still = append(still, key)
	}
	if err := closeAlerts(ctx, n.Store, still); err != nil {
		return storeError(err)
	}
	return nil
}

// tellOwners sends the problem to each Owner, then keeps it as an open alert. If nobody could be
// told it stays unopened, so the next check tries again.
func tellOwners(ctx context.Context, s *store.Store, problem problem, owners []string, send func(to string) error) error {
	told := len(owners) == 0
	for _, to := range owners {
		if err := send(to); err != nil {
			slog.Warn("email an alert", "error", err.Error(), "alert", problem.Key)
			continue
		}
		told = true
	}
	if !told {
		return nil
	}
	tx, err := s.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, "INSERT INTO alerts (key) VALUES ($1) ON CONFLICT (key) DO NOTHING", problem.Key)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func closeAlerts(ctx context.Context, s *store.Store, still []string) error {
	tx, err := s.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "DELETE FROM alerts WHERE NOT key = ANY($1)", still); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// edgesOutFor: an edge counts as out once every edge probing it has failed this long.
const edgesOutFor = 5 * time.Minute

// edges: once the edge address is set, every edge is out of reach of the others, or none has a
// public address. Visitors are still sent to them, but likely reach none.
func (n *Notifier) edges(ctx context.Context, site string, now *[]problem) error {
	var address *string
	err := n.Store.Read().QueryRow(ctx, "SELECT address FROM edge WHERE id = 1").Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && address == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	// An edge is out when some edge probed it lately, and every fresh probe of it has failed three
	// times running, the oldest of those failures at least edgesOutFor ago.
	var edges, out int
	err = n.Store.Read().QueryRow(ctx,
		`SELECT count(*),
		        count(*) FILTER (WHERE EXISTS (
		          SELECT 1 FROM edge_probes p WHERE p.target = s.id AND p.reported_at > now() - interval '1 minute')
		          AND NOT EXISTS (
		          SELECT 1 FROM edge_probes p WHERE p.target = s.id AND p.reported_at > now() - interval '1 minute'
		            AND (p.failures < 3 OR p.ok_at > now() - $1::interval)))
		 FROM servers s
		 WHERE s.deleted_at IS NULL AND s.edge AND s.public_ipv4 IS NOT NULL`,
		edgesOutFor.String()).Scan(&edges, &out)
	if err != nil {
		return err
	}
	if edges > 0 && out < edges {
		return nil
	}
	body := fmt.Sprintf("Every edge has been out of reach of the others for %s, so visitors to %s "+
		"likely reach none of your domains.", edgesOutFor, *address)
	if edges == 0 {
		body = fmt.Sprintf("No server takes public traffic with a public address, so %s sends visitors "+
			"nowhere.", *address)
	}
	*now = append(*now, problem{
		Key:     "edge",
		Subject: "No Meridian edge is reachable",
		Body:    body + "\n\nSee Settings → Edge: " + site + "/settings/edge",
	})
	return nil
}

// github asks GitHub for the App with its key; only a refusal of the key counts.
func (n *Notifier) github(ctx context.Context, site string, open map[string]bool, now *[]problem, keep map[string]bool) {
	const key = "github"
	appKey, ok := n.Git.App()
	if !ok {
		return
	}
	_, err := n.Git.AppInfo(ctx, appKey)
	if err == nil {
		return
	}
	var gitErr *githost.Error
	if errors.As(err, &gitErr) && errors.Is(err, githost.ErrUnauthorized) {
		*now = append(*now, problem{
			Key:     key,
			Subject: "Meridian's GitHub App stopped working",
			Body: fmt.Sprintf("GitHub refused the App's key: %s\n\nPushes don't deploy and repositories can't be "+
				"read until it's fixed. Check the App, or set a new key, in Settings → GitHub: "+
				"%s/settings/github", gitErr.Message, site),
		})
		return
	}
	if open[key] {
		keep[key] = true
	}
}

// disk is a server's root disk.
type disk struct {
	ServerID uuid.UUID
	Hostname string
	Used     int64
	Free     int64
}

func (n *Notifier) disks(ctx context.Context, site string, open map[string]bool, now *[]problem) error {
	rows, err := n.Store.Read().Query(ctx,
		`SELECT id, hostname, disk_used, disk_free FROM servers
         WHERE deleted_at IS NULL AND disk_used IS NOT NULL AND disk_free IS NOT NULL
           AND disk_used + disk_free > 0
         ORDER BY hostname`)
	if err != nil {
		return err
	}
	disks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (disk, error) {
		var d disk
		err := row.Scan(&d.ServerID, &d.Hostname, &d.Used, &d.Free)
		return d, err
	})
	if err != nil {
		return err
	}
	for _, d := range disks {
		key := "disk:" + d.ServerID.String()
		percent := d.Used * 100 / (d.Used + d.Free)
		full := percent >= diskFull || (percent >= diskClear && open[key])
		if !full {
			continue
		}
		gb := func(bytes int64) int64 { return bytes / 1_000_000_000 }
		*now = append(*now, problem{
			Key:     key,
			Subject: fmt.Sprintf("%s's disk is %d%% full", d.Hostname, percent),
			Body: fmt.Sprintf("%s's disk is %d%% full: %d GB used, %d GB free. Builds and images "+
				"fill it; once it is full, builds and deploys on it fail.\n\n%s/servers/%s",
				d.Hostname, percent, gb(d.Used), gb(d.Free), site, d.ServerID),
		})
	}
	return nil
}

// certificates: a domain's certificate expires soon, or has, as its renewals keep failing.
func (n *Notifier) certificates(ctx context.Context, site string, now *[]problem) error {
	rows, err := n.Store.Read().Query(ctx,
		`SELECT c.name, c.not_after, COALESCE(c.last_error, ''), d.service_id
         FROM certificates c JOIN service_domains d ON d.name = c.name
         WHERE c.not_after < $1 ORDER BY c.name`, store.Now().Add(expiresSoon))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, lastError string
		var notAfter time.Time
		var serviceID uuid.UUID
		if err := rows.Scan(&name, &notAfter, &lastError, &serviceID); err != nil {
			return err
		}
		body := fmt.Sprintf("Meridian hasn't been able to renew the certificate of %s, which expires on %s. "+
			"After that, browsers warn its visitors away.", name, notAfter.UTC().Format("2 January 2006"))
		if lastError != "" {
			body += "\n\nThe last error: " + lastError
		}
		*now = append(*now, problem{
			Key:     "certificate:" + name,
			Subject: fmt.Sprintf("%s's certificate isn't renewing", name),
			Body:    body + fmt.Sprintf("\n\n%s/services/%s", site, serviceID),
		})
	}
	return rows.Err()
}
