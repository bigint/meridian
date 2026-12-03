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
	"sort"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// Origin is where the tunnel sends every request: Torii's tunnel listener on
// the node's meridian network, which trusts the connector's forwarded
// headers and routes by Host, to this node's service or over the mesh to
// the node the service runs on.
const Origin = "http://torii:8080"

// Every is how often the reconciler runs without being kicked.
const Every = 30 * time.Second

// minGap is the least time between two passes, however often kicked.
const minGap = 5 * time.Second

// tokenPurpose is what the tunnel's token is sealed for.
const tokenPurpose = "tunnel/1/token"

// TunnelToken opens the token every node's connector runs the tunnel with;
// ok is false while the tunnel isn't made.
func TunnelToken(ctx context.Context, q *db.Queries, v *vault.Vault) (string, bool, error) {
	t, err := q.GetTunnel(ctx)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (!t.TunnelID.Valid || t.TokenCiphertext == nil)) || v == nil {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	token, err := v.OpenFor(tokenPurpose, t.TokenNonce, t.TokenCiphertext)
	if err != nil {
		return "", false, fmt.Errorf("tunnel token: %w", err)
	}
	return token, true, nil
}

// Status is how the last pass went.
type Status struct {
	At       time.Time
	Problems []string
}

// Reconciler makes Cloudflare match Meridian's record: one tunnel, a domain
// for every service in the zone, and a DNS record for each of every
// service's domains, pointing at the tunnel.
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
	run  sync.Mutex // one pass, change or disconnect at a time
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

// Client is a client for token.
func (r *Reconciler) Client(token string) *Client { return &Client{Token: token, HTTP: r.HTTP} }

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

// SaveToken checks and keeps the API token, then passes soon. It returns
// the zone in use, "" when CLOUDFLARE_ZONE still needs setting.
func (r *Reconciler) SaveToken(ctx context.Context, token string) (string, error) {
	r.run.Lock()
	zone, err := SaveToken(ctx, r.Store, r.Vault, r.Client(token), r.now())
	r.run.Unlock()
	if err == nil {
		r.Kick()
	}
	return zone, err
}

// SetZone sets the zone the domains Meridian makes go in, then passes soon.
// Services' domains move to it.
func (r *Reconciler) SetZone(ctx context.Context, zone string) error {
	r.run.Lock()
	token, ok, err := Token(ctx, r.Store, r.Vault)
	switch {
	case err == nil && !ok:
		err = ErrNoToken
	case err == nil:
		err = SetZone(ctx, r.Store, r.Vault, r.Client(token), zone, r.now())
	}
	r.run.Unlock()
	if err == nil {
		r.Kick()
	}
	return err
}

// Pass brings Cloudflare in line once. Each record that fails is a problem
// of the pass; the rest go on. It returns an error only when the record
// itself can't be read or written.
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
	p := &pass{r: r, s: s, c: r.Client(s.Token)}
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
	zones, err := p.c.ListZones(ctx)
	if err != nil {
		p.problem("The zones the token can see couldn't be read: %v", err)
		return nil
	}
	target, err := p.tunnel(ctx)
	if err != nil || target == "" {
		return err
	}
	return p.records(ctx, zones, target)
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

// tunnel makes the tunnel when there is none, or none in the account in
// use, and reads its status. It returns the tunnel's CNAME target, "" while
// it has none.
func (p *pass) tunnel(ctx context.Context) (string, error) {
	t, err := db.New(p.r.Store.ReadDB()).GetTunnel(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if t, err = p.newRow(ctx); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	case t.AccountID != p.s.AccountID:
		if err := p.drop(ctx, t); err != nil {
			p.problem("The tunnel %s in the old account wasn't deleted: %v; delete it in Cloudflare", t.Name, err)
			if err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteTunnel(ctx) }); err != nil {
				return "", err
			}
		}
		if t, err = p.newRow(ctx); err != nil {
			return "", err
		}
	}
	if !t.TunnelID.Valid {
		if t, err = p.make(ctx, t); err != nil {
			p.note(ctx, t, err)
			p.problem("No tunnel yet: %v", err)
			return "", nil
		}
		p.moved = true
	}
	gone, err := p.check(ctx, t)
	if gone {
		p.problem("The tunnel was deleted at Cloudflare; Meridian makes it again")
		return "", err
	}
	if err != nil {
		p.problem("The tunnel's status couldn't be read: %v", err)
	}
	return TunnelTarget(t.TunnelID.String), nil
}

// newRow names the tunnel before Cloudflare makes it.
func (p *pass) newRow(ctx context.Context) (db.Tunnel, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return db.Tunnel{}, err
	}
	at := store.Time{Time: p.r.now()}
	var t db.Tunnel
	err := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		t, err = db.New(tx).CreateTunnel(ctx, db.CreateTunnelParams{
			AccountID: p.s.AccountID, Name: "meridian-" + hex.EncodeToString(b), CreatedAt: at, UpdatedAt: at,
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
	nonce, ct, err := p.r.Vault.SealFor(tokenPurpose, token)
	if err != nil {
		return t, err
	}
	t.TunnelID = sql.NullString{String: cf.ID, Valid: true}
	t.TokenNonce, t.TokenCiphertext = nonce, ct
	err = p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelMade(ctx, db.SetTunnelMadeParams{
			TunnelID: t.TunnelID, TokenNonce: nonce, TokenCiphertext: ct, UpdatedAt: store.Time{Time: p.r.now()},
		})
	})
	return t, err
}

// check reads the tunnel's status. A tunnel deleted at Cloudflare is
// forgotten, so the next pass makes it again; gone says so.
func (p *pass) check(ctx context.Context, t db.Tunnel) (gone bool, err error) {
	cf, err := p.c.GetTunnel(ctx, p.s.AccountID, t.TunnelID.String)
	if IsNotFound(err) || (err == nil && cf.DeletedAt != nil) {
		p.moved = true
		return true, p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).SetTunnelMade(ctx, db.SetTunnelMadeParams{UpdatedAt: store.Time{Time: p.r.now()}})
		})
	}
	if err != nil {
		p.note(ctx, t, err)
		return false, err
	}
	status := sql.NullString{String: cf.Status, Valid: cf.Status != ""}
	if status != t.Status || int64(len(cf.Connections)) != t.Connections {
		p.moved = true
	}
	return false, p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelStatus(ctx, db.SetTunnelStatusParams{
			Status: status, Connections: int64(len(cf.Connections)),
			CheckedAt: store.NullTime{Time: store.Time{Time: p.r.now()}, Valid: true},
		})
	})
}

// note keeps err as the tunnel's error.
func (p *pass) note(ctx context.Context, t db.Tunnel, err error) {
	werr := p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetTunnelStatus(ctx, db.SetTunnelStatusParams{
			Status: t.Status, Connections: t.Connections, Error: sql.NullString{String: err.Error(), Valid: true},
			CheckedAt: store.NullTime{Time: store.Time{Time: p.r.now()}, Valid: true},
		})
	})
	if werr != nil {
		p.r.log().Warn("cloudflare: note the tunnel's error", "error", werr)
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
	return p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteTunnel(ctx) })
}

type want struct {
	zone    string
	service int64
}

// records makes, points and deletes DNS records so that each of every
// service's domains is a CNAME to the tunnel: the one Meridian made in the
// zone, and each of its own in whichever zone the token sees it in.
func (p *pass) records(ctx context.Context, zones []Zone, target string) error {
	q := db.New(p.r.Store.ReadDB())
	services, err := q.ListServiceDomains(ctx)
	if err != nil {
		return err
	}
	custom, err := q.ListCustomDomains(ctx)
	if err != nil {
		return err
	}
	wanted := map[string]want{}
	for _, s := range services {
		if s.Domain.Valid && InZone(s.Domain.String, p.s.ZoneName) {
			wanted[s.Domain.String] = want{zone: p.s.ZoneID, service: s.ID}
		}
	}
	for _, d := range custom {
		z, ok := ZoneFor(zones, d.Name)
		if !ok {
			p.problem("%s isn't in a zone the token can see: add its domain to the Cloudflare account", d.Name)
			continue
		}
		wanted[d.Name] = want{zone: z.ID, service: d.ServiceID}
	}
	rows, err := q.ListDNSRecords(ctx)
	if err != nil {
		return err
	}
	have := map[string]db.ListDNSRecordsRow{}
	for _, row := range rows {
		if w, ok := wanted[row.Name]; ok && w.zone == row.ZoneID {
			have[row.Name] = row
			continue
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
	names := make([]string, 0, len(wanted))
	for name := range wanted {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w := wanted[name]
		row, ok := have[name]
		if ok && row.Content == target && row.ServiceID.Int64 == w.service {
			continue
		}
		id := row.RecordID
		if !ok {
			found, exists, err := p.c.FindRecord(ctx, w.zone, name)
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
		rec, err := p.c.PutCNAME(ctx, w.zone, id, name, target)
		if err != nil {
			p.problem("%s: %v", name, err)
			continue
		}
		err = p.r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).PutDNSRecord(ctx, db.PutDNSRecordParams{
				ZoneID: w.zone, Name: name, RecordID: rec.ID, Content: target,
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

// Disconnect deletes every record Meridian made and the tunnel at
// Cloudflare, then forgets the token, the zone, and the domains made in it.
// What Cloudflare refused to delete, or what couldn't be deleted without
// the token, is returned, to be deleted by hand.
func (r *Reconciler) Disconnect(ctx context.Context) ([]string, error) {
	r.run.Lock()
	defer r.run.Unlock()
	q := db.New(r.Store.ReadDB())
	zone, hasZone, err := ZoneName(ctx, q)
	if err != nil {
		return nil, err
	}
	records, err := q.ListDNSRecords(ctx)
	if err != nil {
		return nil, err
	}
	t, err := q.GetTunnel(ctx)
	hasTunnel := err == nil && t.TunnelID.Valid
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var left []string
	token, ok, err := Token(ctx, r.Store, r.Vault)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		for _, row := range records {
			left = append(left, "DNS record "+row.Name)
		}
		if hasTunnel {
			left = append(left, "tunnel "+t.Name)
		}
	default:
		c := r.Client(token)
		for _, row := range records {
			if err := c.DeleteRecord(ctx, row.ZoneID, row.RecordID); err != nil {
				left = append(left, fmt.Sprintf("DNS record %s: %v", row.Name, err))
			}
		}
		if hasTunnel {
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
		if err := q.DeleteTunnel(ctx); err != nil {
			return err
		}
		if hasZone {
			if err := q.ClearDomainsIn(ctx, db.ClearDomainsInParams{UpdatedAt: at, Suffix: sql.NullString{String: "%." + zone, Valid: true}}); err != nil {
				return err
			}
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
