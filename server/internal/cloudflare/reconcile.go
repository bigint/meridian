package cloudflare

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// Origin is where every tunnel sends its requests: Torii's tunnel listener
// on the node's meridian network, which trusts the connector's forwarded
// headers and routes by Host.
const Origin = "http://torii:8080"

// Every is how often the reconciler runs without being kicked.
const Every = 30 * time.Second

// minGap is the least time between two passes, however often kicked.
const minGap = 5 * time.Second

// TokenPurpose is what a tunnel's token is sealed for.
func TokenPurpose(id int64) string { return "tunnel/" + strconv.FormatInt(id, 10) + "/token" }

// Status is how the last pass went.
type Status struct {
	At       time.Time
	Problems []string
}

// Reconciler makes Cloudflare match Meridian's record: a tunnel for every
// node and none for servers gone, a domain for every service, and a DNS
// record for every placed service pointing at its node's tunnel.
type Reconciler struct {
	Store *store.Store
	Vault *vault.Vault
	HTTP  *http.Client
	Log   *slog.Logger
	Now   func() time.Time
	// Changed tells open pages something moved; may be nil.
	Changed func()

	once sync.Once
	kick chan struct{}
	run  sync.Mutex // one pass, connect or disconnect at a time
	mu   sync.Mutex
	last Status
}

func (r *Reconciler) init() { r.once.Do(func() { r.kick = make(chan struct{}, 1) }) }

func (r *Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Reconciler) log() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return r.Log
}

func (r *Reconciler) client(token string) *Client { return &Client{Token: token, HTTP: r.HTTP} }

// Kick asks for a pass soon; kicks while one is waiting count once.
func (r *Reconciler) Kick() {
	r.init()
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Last is how the last pass went.
func (r *Reconciler) Last() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Run passes every Every and when kicked, until ctx ends.
func (r *Reconciler) Run(ctx context.Context) {
	r.init()
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		if err := r.Pass(ctx); err != nil && ctx.Err() == nil {
			r.log().Warn("cloudflare", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(minGap):
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.kick:
		}
	}
}

// Connect keeps the token and zone, then passes at once.
func (r *Reconciler) Connect(ctx context.Context, token, zone string) (Settings, error) {
	r.run.Lock()
	s, err := Connect(ctx, r.Store, r.Vault, r.client(token), zone, r.now())
	r.run.Unlock()
	if err == nil {
		r.Kick()
	}
	return s, err
}

// Pass brings Cloudflare in line once. Each tunnel and record that fails is
// a problem of the pass; the rest go on. It returns an error only when the
// record itself can't be read or written.
func (r *Reconciler) Pass(ctx context.Context) error {
	r.run.Lock()
	defer r.run.Unlock()
	s, err := Load(ctx, r.Store, r.Vault)
	if errors.Is(err, ErrNotConnected) {
		r.set(Status{})
		return nil
	} else if err != nil {
		return err
	}
	p := &pass{r: r, s: s, c: r.client(s.Token)}
	err = p.run(ctx)
	r.set(Status{At: r.now(), Problems: p.problems})
	if p.moved && r.Changed != nil {
		r.Changed()
	}
	return err
}

func (r *Reconciler) set(s Status) {
	r.mu.Lock()
	r.last = s
	r.mu.Unlock()
}

type pass struct {
	r        *Reconciler
	s        Settings
	c        *Client
	problems []string
	moved    bool
}

func (p *pass) problem(format string, args ...any) {
	p.problems = append(p.problems, fmt.Sprintf(format, args...))
}

func (p *pass) run(ctx context.Context) error {
	if err := p.domains(ctx); err != nil {
		return err
	}
	targets, err := p.tunnels(ctx)
	if err != nil {
		return err
	}
	return p.records(ctx, targets)
}

// domains gives every service without a domain in the zone one.
func (p *pass) domains(ctx context.Context) error {
	rows, err := db.New(p.r.Store.ReadDB()).ListServiceDomains(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Domain.Valid && InZone(row.Domain.String, p.s.ZoneName) {
			continue
		}
		err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			_, err := AssignDomain(ctx, db.New(tx), row.ID, row.Name, row.ProjectName, p.s.ZoneName, p.r.now())
			return err
		})
		if err != nil {
			return err
		}
		p.moved = true
	}
	return nil
}

// tunnels makes a tunnel for every node that has none, deletes those of
// servers gone, and reads each one's status. It returns each node's CNAME
// target.
func (p *pass) tunnels(ctx context.Context) (map[int64]string, error) {
	q := db.New(p.r.Store.ReadDB())
	nodes, err := q.ListLiveNodes(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListTunnels(ctx)
	if err != nil {
		return nil, err
	}
	have := map[int64]db.Tunnel{}
	for _, t := range rows {
		gone := t.ServerDeletedAt.Valid || !t.ServerNodeIndex.Valid || t.AccountID != p.s.AccountID
		row := db.Tunnel{ID: t.ID, ServerID: t.ServerID, AccountID: t.AccountID, Name: t.Name, TunnelID: t.TunnelID,
			TokenNonce: t.TokenNonce, TokenCiphertext: t.TokenCiphertext, Status: t.Status}
		if !gone {
			have[t.ServerID] = row
			continue
		}
		if err := p.drop(ctx, row); err != nil {
			p.problem("Tunnel %s of %s wasn't deleted: %v", t.Name, t.ServerName, err)
			// A live node in a new account gets a new tunnel: the old one,
			// in the old account, is left for you to delete.
			if !t.ServerDeletedAt.Valid && t.ServerNodeIndex.Valid {
				if err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteTunnel(ctx, t.ID) }); err != nil {
					return nil, err
				}
			}
		}
	}
	targets := map[int64]string{}
	for _, n := range nodes {
		t, ok := have[n.ID]
		if !ok {
			if t, err = p.newRow(ctx, n); err != nil {
				return nil, err
			}
		}
		if !t.TunnelID.Valid {
			if t, err = p.make(ctx, t); err != nil {
				p.note(ctx, t, err)
				p.problem("No tunnel for %s yet: %v", n.Name, err)
				continue
			}
			p.moved = true
		}
		if err := p.check(ctx, t); err != nil {
			p.problem("Tunnel of %s: %v", n.Name, err)
			continue
		}
		targets[n.ID] = TunnelTarget(t.TunnelID.String)
	}
	return targets, nil
}

// newRow names a node's tunnel before Cloudflare makes it.
func (p *pass) newRow(ctx context.Context, n db.Server) (db.Tunnel, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return db.Tunnel{}, err
	}
	at := store.Time{Time: p.r.now()}
	var t db.Tunnel
	err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		t, err = db.New(tx).CreateTunnel(ctx, db.CreateTunnelParams{
			ServerID: n.ID, AccountID: p.s.AccountID, Name: "meridian-" + n.Name + "-" + hex.EncodeToString(b),
			CreatedAt: at, UpdatedAt: at,
		})
		return err
	})
	return t, err
}

// make has Cloudflare make t's tunnel, or finds the one a crashed pass made,
// points it at Origin and keeps its token.
func (p *pass) make(ctx context.Context, t db.Tunnel) (db.Tunnel, error) {
	cf, found, err := p.c.FindTunnel(ctx, p.s.AccountID, t.Name)
	if err != nil {
		return t, err
	}
	if !found {
		if cf, err = p.c.CreateTunnel(ctx, p.s.AccountID, t.Name); err != nil {
			return t, err
		}
	}
	if err := p.c.ConfigureTunnel(ctx, p.s.AccountID, cf.ID, Origin); err != nil {
		return t, err
	}
	token, err := p.c.TunnelToken(ctx, p.s.AccountID, cf.ID)
	if err != nil {
		return t, err
	}
	nonce, ct, err := p.r.Vault.SealFor(TokenPurpose(t.ID), token)
	if err != nil {
		return t, err
	}
	t.TunnelID = sql.NullString{String: cf.ID, Valid: true}
	t.TokenNonce, t.TokenCiphertext = nonce, ct
	err = p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelMade(ctx, db.SetTunnelMadeParams{
			TunnelID: t.TunnelID, TokenNonce: nonce, TokenCiphertext: ct, UpdatedAt: store.Time{Time: p.r.now()}, ID: t.ID,
		})
	})
	return t, err
}

// check reads the tunnel's status. A tunnel deleted at Cloudflare is
// forgotten, so the next pass makes it again.
func (p *pass) check(ctx context.Context, t db.Tunnel) error {
	cf, err := p.c.GetTunnel(ctx, p.s.AccountID, t.TunnelID.String)
	if IsNotFound(err) || (err == nil && cf.DeletedAt != nil) {
		err = p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).SetTunnelMade(ctx, db.SetTunnelMadeParams{UpdatedAt: store.Time{Time: p.r.now()}, ID: t.ID})
		})
		if err != nil {
			return err
		}
		p.moved = true
		return errors.New("deleted at Cloudflare; making it again")
	}
	if err != nil {
		p.note(ctx, t, err)
		return err
	}
	status := sql.NullString{String: cf.Status, Valid: cf.Status != ""}
	if status != t.Status {
		p.moved = true
	}
	return p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelStatus(ctx, db.SetTunnelStatusParams{
			Status: status, Connections: int64(len(cf.Connections)),
			CheckedAt: store.NullTime{Time: store.Time{Time: p.r.now()}, Valid: true}, ID: t.ID,
		})
	})
}

// note keeps err as the tunnel's error.
func (p *pass) note(ctx context.Context, t db.Tunnel, err error) {
	werr := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelStatus(ctx, db.SetTunnelStatusParams{
			Status: t.Status, Error: sql.NullString{String: err.Error(), Valid: true},
			CheckedAt: store.NullTime{Time: store.Time{Time: p.r.now()}, Valid: true}, ID: t.ID,
		})
	})
	if werr != nil {
		p.r.log().Warn("cloudflare: note a tunnel's error", "error", werr)
	}
}

// drop deletes t at Cloudflare, then forgets it.
func (p *pass) drop(ctx context.Context, t db.Tunnel) error {
	if t.TunnelID.Valid {
		if err := p.c.DeleteTunnel(ctx, t.AccountID, t.TunnelID.String); err != nil {
			return err
		}
	}
	p.moved = true
	return p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteTunnel(ctx, t.ID) })
}

type want struct {
	service int64
	content string
}

// records makes, points and deletes DNS records so that each placed
// service's domain is a CNAME to its node's tunnel.
func (p *pass) records(ctx context.Context, targets map[int64]string) error {
	q := db.New(p.r.Store.ReadDB())
	services, err := q.ListServiceDomains(ctx)
	if err != nil {
		return err
	}
	wanted := map[string]want{}
	for _, s := range services {
		if !s.Domain.Valid || !InZone(s.Domain.String, p.s.ZoneName) || !s.ServerID.Valid {
			continue
		}
		if target, ok := targets[s.ServerID.Int64]; ok {
			wanted[s.Domain.String] = want{service: s.ID, content: target}
		}
	}
	rows, err := q.ListDNSRecords(ctx)
	if err != nil {
		return err
	}
	have := map[string]db.ListDNSRecordsRow{}
	for _, row := range rows {
		// A record of a service gone or unplaced, or in another zone, goes;
		// one whose node has no tunnel this pass stays until it has again.
		if row.ZoneID == p.s.ZoneID {
			if _, ok := wanted[row.Name]; ok {
				have[row.Name] = row
				continue
			}
			if p.waiting(services, row.Name) {
				continue
			}
		}
		if err := p.c.DeleteRecord(ctx, row.ZoneID, row.RecordID); err != nil {
			p.problem("%s wasn't deleted: %v", row.Name, err)
			continue
		}
		if err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteDNSRecord(ctx, row.ID) }); err != nil {
			return err
		}
		p.moved = true
	}
	for name, w := range wanted {
		row, ok := have[name]
		if ok && row.Content == w.content && row.ServiceID.Int64 == w.service {
			continue
		}
		id := row.RecordID
		if !ok {
			found, exists, err := p.c.FindRecord(ctx, p.s.ZoneID, name)
			if err != nil {
				p.problem("%s: %v", name, err)
				continue
			}
			if exists && (found.Type != "CNAME" || found.Comment != recordComment) {
				p.problem("%s already has a %s record Meridian didn't make; delete it in Cloudflare to serve the service there", name, found.Type)
				continue
			}
			id = found.ID
		}
		rec, err := p.c.PutCNAME(ctx, p.s.ZoneID, id, name, w.content)
		if err != nil {
			p.problem("%s: %v", name, err)
			continue
		}
		err = p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).PutDNSRecord(ctx, db.PutDNSRecordParams{
				ZoneID: p.s.ZoneID, Name: name, RecordID: rec.ID, Content: w.content,
				ServiceID: sql.NullInt64{Int64: w.service, Valid: true}, UpdatedAt: store.Time{Time: p.r.now()},
			})
		})
		if err != nil {
			return err
		}
		p.moved = true
	}
	return nil
}

// waiting says whether name is still a placed service's domain, whose node
// has no tunnel this pass.
func (p *pass) waiting(services []db.ListServiceDomainsRow, name string) bool {
	for _, s := range services {
		if s.Domain.Valid && s.Domain.String == name && s.ServerID.Valid {
			return true
		}
	}
	return false
}

// Disconnect deletes every record and tunnel Meridian made at Cloudflare,
// then forgets the token, the zone, and the domains made in it. What
// Cloudflare refused to delete, or what couldn't be deleted without the
// token, is returned, to be deleted by hand.
func (r *Reconciler) Disconnect(ctx context.Context) ([]string, error) {
	r.run.Lock()
	defer r.run.Unlock()
	q := db.New(r.Store.ReadDB())
	zone, ok, err := ZoneName(ctx, q)
	if err != nil || !ok {
		return nil, err
	}
	records, err := q.ListDNSRecords(ctx)
	if err != nil {
		return nil, err
	}
	tunnels, err := q.ListTunnels(ctx)
	if err != nil {
		return nil, err
	}
	var left []string
	s, err := Load(ctx, r.Store, r.Vault)
	switch {
	case errors.Is(err, ErrNotConnected):
		for _, row := range records {
			left = append(left, "DNS record "+row.Name)
		}
		for _, t := range tunnels {
			if t.TunnelID.Valid {
				left = append(left, "tunnel "+t.Name)
			}
		}
	case err != nil:
		return nil, err
	default:
		c := r.client(s.Token)
		for _, row := range records {
			if err := c.DeleteRecord(ctx, row.ZoneID, row.RecordID); err != nil {
				left = append(left, fmt.Sprintf("DNS record %s: %v", row.Name, err))
			}
		}
		for _, t := range tunnels {
			if !t.TunnelID.Valid {
				continue
			}
			if err := c.DeleteTunnel(ctx, t.AccountID, t.TunnelID.String); err != nil {
				left = append(left, fmt.Sprintf("tunnel %s: %v", t.Name, err))
			}
		}
	}
	at := store.Time{Time: r.now()}
	err = r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.DeleteAllDNSRecords(ctx); err != nil {
			return err
		}
		if err := q.DeleteAllTunnels(ctx); err != nil {
			return err
		}
		if err := q.ClearDomainsIn(ctx, db.ClearDomainsInParams{UpdatedAt: at, Suffix: sql.NullString{String: "%." + zone, Valid: true}}); err != nil {
			return err
		}
		if err := q.DeleteCloudflare(ctx); err != nil {
			return err
		}
		return q.DeleteGlobalSecret(ctx, secretToken)
	})
	if err != nil {
		return left, err
	}
	r.set(Status{})
	if r.Changed != nil {
		r.Changed()
	}
	return left, nil
}
