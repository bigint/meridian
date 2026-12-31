// Package acme gets each service domain a certificate from Let's Encrypt, once the domain reaches
// Meridian, and renews it. Only the leader runs it. The certificates are kept in Postgres, their
// keys sealed, and edges fetch them.
package acme

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	xacme "golang.org/x/crypto/acme"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/bigint/meridian/server/vault"
)

const (
	every = 15 * time.Second
	// Rows looked at in a pass, oldest due first.
	duePerPass = 50
	// Orders in a pass: about 12 a minute, far under Let's Encrypt's limits.
	ordersPerPass = 3
	// Pointing checks at once.
	checksAtOnce = 8
	orderTimeout = 3 * time.Minute
	authzTimeout = 2 * time.Minute
	// An open challenge is answered this long.
	challengeOpen = 10 * time.Minute
	errorMax      = 500
)

// Issuer orders and renews certificates.
type Issuer struct {
	Store     *store.Store
	Vault     *vault.Vault
	Directory string
	// Asks each domain whether it reaches Meridian.
	Pointed *http.Client
	// Meridian's own address, for the links in the emails.
	Site *url.URL
	// Nil until the account is ready.
	client *xacme.Client
}

// Spawn runs the issuer until the lead is lost.
func Spawn(issuer *Issuer, t *tasks.Tasks) {
	group := t.Group("acme")
	ctx := group.Context()
	group.Go(func() {
		for {
			issuer.pass(ctx)
			if !hub.Sleep(ctx, every) {
				return
			}
		}
	})
}

// due is a certificate to look at.
type due struct {
	name      string
	state     string
	createdAt time.Time
}

func (i *Issuer) pass(ctx context.Context) {
	now := time.Now()
	rows, err := i.due(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("certificates: " + err.Error())
		}
		return
	}
	if len(rows) == 0 {
		return
	}
	ids, err := i.serverIDs(ctx)
	if err != nil {
		slog.Warn("certificates: " + err.Error())
		return
	}

	var order []string
	var waiting []due
	for _, row := range rows {
		if row.state == "waiting_for_dns" {
			waiting = append(waiting, row)
		} else {
			order = append(order, row.name)
		}
	}
	order = append(order, i.checkPointing(ctx, waiting, ids, now)...)
	for _, name := range order[:min(len(order), ordersPerPass)] {
		if ctx.Err() != nil {
			return
		}
		i.order(ctx, name)
	}
}

// checkPointing asks each waiting domain whether it reaches Meridian, and is those that do, now
// issuing. The rest are looked at again later.
func (i *Issuer) checkPointing(ctx context.Context, waiting []due, ids map[uuid.UUID]bool, now time.Time) []string {
	pointed := make([]bool, len(waiting))
	var wg sync.WaitGroup
	slots := make(chan struct{}, checksAtOnce)
	for index, row := range waiting {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			pointed[index] = Pointed(ctx, i.Pointed, row.name, ids)
		})
	}
	wg.Wait()
	var ready []string
	for index, row := range waiting {
		if pointed[index] {
			err := i.exec(ctx,
				`UPDATE certificates SET state = 'issuing', updated_at = $2
				 WHERE name = $1 AND state = 'waiting_for_dns'`, row.name, now)
			if err != nil {
				slog.Warn("certificates: " + err.Error())
				continue
			}
			ready = append(ready, row.name)
			continue
		}
		err := i.exec(ctx,
			"UPDATE certificates SET next_try_at = $2 WHERE name = $1 AND state = 'waiting_for_dns'",
			row.name, Waiting(row.createdAt, now))
		if err != nil {
			slog.Warn("certificates: " + err.Error())
		}
	}
	return ready
}

func (i *Issuer) due(ctx context.Context, now time.Time) ([]due, error) {
	rows, err := i.Store.Read().Query(ctx,
		`SELECT name, state, created_at FROM certificates
		 WHERE next_try_at <= $1 AND state <> 'failed'
		 ORDER BY next_try_at, name LIMIT $2`, now, duePerPass)
	if err != nil {
		return nil, fmt.Errorf("read due certificates: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
		var d due
		err := row.Scan(&d.name, &d.state, &d.createdAt)
		return d, err
	})
}

// serverIDs is every server's id: a domain answering any of them reaches Meridian's edges.
func (i *Issuer) serverIDs(ctx context.Context) (map[uuid.UUID]bool, error) {
	rows, err := i.Store.Read().Query(ctx, "SELECT id FROM servers WHERE deleted_at IS NULL")
	if err != nil {
		return nil, fmt.Errorf("read servers: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("read servers: %w", err)
	}
	ids := make(map[uuid.UUID]bool, len(list))
	for _, id := range list {
		ids[id] = true
	}
	return ids, nil
}

// errRemoved: the domain went while its certificate was being ordered.
var errRemoved = errors.New("the domain was removed")

// order gets name a certificate, and keeps what came of it.
func (i *Issuer) order(parent context.Context, name string) {
	ctx, cancel := context.WithTimeout(parent, orderTimeout)
	defer cancel()
	issued, err := i.issue(ctx, name)
	// Its challenges are done with either way.
	if cleanErr := i.exec(context.WithoutCancel(ctx), "DELETE FROM acme_challenges WHERE name = $1", name); cleanErr != nil {
		slog.Warn("certificates: " + cleanErr.Error())
	}
	if parent.Err() != nil {
		return
	}
	if errors.Is(err, errRemoved) {
		return
	}
	if err != nil {
		i.failed(parent, name, err)
		return
	}
	if err := i.store(parent, name, issued); err != nil {
		if errors.Is(err, errRemoved) {
			return
		}
		slog.Warn("certificates: " + err.Error())
		return
	}
	slog.Info("certificate issued", "domain", name, "expires", issued.notAfter.Format(time.DateOnly))
}

type certificate struct {
	chainPEM string
	keyPEM   string
	serial   string
	notAfter time.Time
}

func (i *Issuer) issue(ctx context.Context, name string) (certificate, error) {
	client, err := i.account(ctx)
	if err != nil {
		return certificate{}, err
	}
	order, err := client.AuthorizeOrder(ctx, xacme.DomainIDs(name))
	if err != nil {
		return certificate{}, err
	}
	for _, url := range order.AuthzURLs {
		if err := i.authorize(ctx, client, name, url); err != nil {
			return certificate{}, err
		}
	}
	order, err = client.WaitOrder(ctx, order.URI)
	if err != nil {
		return certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return certificate{}, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{name}}, key)
	if err != nil {
		return certificate{}, err
	}
	chain, _, err := client.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return certificate{}, err
	}
	if len(chain) == 0 {
		return certificate{}, errors.New("the CA sent no certificate")
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return certificate{}, fmt.Errorf("the CA's certificate: %w", err)
	}
	var pemChain strings.Builder
	for _, der := range chain {
		_ = pem.Encode(&pemChain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return certificate{}, err
	}
	return certificate{
		chainPEM: pemChain.String(),
		keyPEM:   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		serial:   leaf.SerialNumber.Text(16),
		notAfter: leaf.NotAfter,
	}, nil
}

// authorize answers one authorization's HTTP-01 challenge: any replica serves the answer from
// Postgres, wherever the edge sends Let's Encrypt's request.
func (i *Issuer) authorize(ctx context.Context, client *xacme.Client, name string, url string) error {
	authz, err := client.GetAuthorization(ctx, url)
	if err != nil {
		return err
	}
	if authz.Status == xacme.StatusValid {
		return nil
	}
	var challenge *xacme.Challenge
	for _, offered := range authz.Challenges {
		if offered.Type == "http-01" {
			challenge = offered
		}
	}
	if challenge == nil {
		return errors.New("the CA offered no HTTP challenge")
	}
	answer, err := client.HTTP01ChallengeResponse(challenge.Token)
	if err != nil {
		return err
	}
	err = i.exec(ctx,
		`INSERT INTO acme_challenges (token, name, key_authorization, expires_at)
		 SELECT $1, $2, $3, $4 WHERE EXISTS (SELECT 1 FROM certificates WHERE name = $2)
		 ON CONFLICT (token) DO UPDATE SET key_authorization = excluded.key_authorization, expires_at = excluded.expires_at`,
		challenge.Token, name, answer, time.Now().Add(challengeOpen))
	if err != nil {
		return err
	}
	gone, err := i.removed(ctx, name)
	if err != nil {
		return err
	}
	if gone {
		return errRemoved
	}
	if _, err := client.Accept(ctx, challenge); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, authzTimeout)
	defer cancel()
	_, err = client.WaitAuthorization(waitCtx, authz.URI)
	return err
}

func (i *Issuer) removed(ctx context.Context, name string) (bool, error) {
	var exists bool
	err := i.Store.Read().QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM certificates WHERE name = $1)", name).Scan(&exists)
	return !exists, err
}

// store keeps an issued certificate, its key sealed; errRemoved when its row is gone.
func (i *Issuer) store(ctx context.Context, name string, issued certificate) error {
	sealed := i.Vault.SealString(vault.BindingCertificateKey(name), issued.keyPEM)
	now := time.Now()
	tx, err := i.Store.Shared(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	tag, err := tx.Exec(ctx,
		`UPDATE certificates SET state = 'issued', chain_pem = $2, key = $3, serial = $4, not_after = $5,
		   attempts = 0, first_failed_at = NULL, retry_after = NULL, last_error = NULL,
		   next_try_at = $6, updated_at = $7
		 WHERE name = $1`,
		name, issued.chainPEM, sealed, issued.serial, issued.notAfter, RenewAt(issued.notAfter), now)
	if err != nil {
		return fmt.Errorf("keep the certificate of %s: %w", name, err)
	}
	if tag.RowsAffected() == 0 {
		return errRemoved
	}
	return tx.Commit(ctx)
}

// failed counts a failed order and schedules the next. One that had a certificate keeps serving
// it, and is tried for as long as that lasts; one with none gives up after 72 hours, until a person
// asks again.
func (i *Issuer) failed(ctx context.Context, name string, cause error) {
	now := time.Now()
	message := problem(cause)
	slog.Warn("certificate not issued", "domain", name, "error", message)

	tx, err := i.Store.Shared(ctx)
	if err != nil {
		slog.Warn("certificates: " + err.Error())
		return
	}
	defer tx.Rollback(context.Background())
	var attempts int
	var firstFailedAt, notAfter *time.Time
	var hasChain bool
	err = tx.QueryRow(ctx,
		"SELECT attempts, first_failed_at, not_after, chain_pem IS NOT NULL FROM certificates WHERE name = $1 FOR UPDATE",
		name).Scan(&attempts, &firstFailedAt, &notAfter, &hasChain)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		slog.Warn("certificates: " + err.Error())
		return
	}
	attempts++
	first := now
	if firstFailedAt != nil {
		first = *firstFailedAt
	}
	var retryAfter *time.Time
	if wait, ok := xacme.RateLimit(cause); ok && wait > 0 {
		at := now.Add(wait)
		retryAfter = &at
	}
	next := NextTry(attempts, first, notAfter, retryAfter, now)
	// Without a certificate, the next try checks first that the domain still reaches Meridian.
	state := "waiting_for_dns"
	if hasChain {
		state = "issued"
	}
	if GaveUp(first, notAfter, now) {
		state = "failed"
	}
	_, err = tx.Exec(ctx,
		`UPDATE certificates SET state = $2, attempts = $3, first_failed_at = $4, retry_after = $5,
		   last_error = $6, next_try_at = $7, updated_at = $8
		 WHERE name = $1`,
		name, state, attempts, first, retryAfter, message, next, now)
	if err != nil {
		slog.Warn("certificates: " + err.Error())
		return
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Warn("certificates: " + err.Error())
		return
	}
	if state == "failed" {
		problem := notify.DomainProblem{
			Domain:  name,
			Message: "Meridian gave up getting it a certificate after 72 hours of trying: " + message,
		}
		if err := notify.DomainProblems(ctx, i.Store, i.Vault, i.Site, []notify.DomainProblem{problem}); err != nil {
			slog.Warn("certificates: tell the project: " + err.Error())
		}
	}
}

// problem is what to tell a person about a failed order: the CA's own words when it gave them.
func problem(err error) string {
	message := err.Error()
	var acmeErr *xacme.Error
	var authzErr *xacme.AuthorizationError
	var orderErr *xacme.OrderError
	switch {
	case errors.As(err, &authzErr):
		message = authzErr.Error()
	case errors.As(err, &orderErr):
		message = orderErr.Error()
	case errors.As(err, &acmeErr) && acmeErr.Detail != "":
		message = acmeErr.Detail
	case errors.Is(err, context.DeadlineExceeded):
		message = "Let's Encrypt didn't finish in time."
	}
	return proto.Cut(message, errorMax)
}

// account is the ACME client, registered once with the install's own key. No contact address:
// Let's Encrypt sends no expiry mail, and Meridian renews by itself.
func (i *Issuer) account(ctx context.Context) (*xacme.Client, error) {
	if i.client != nil {
		return i.client, nil
	}
	key, err := i.accountKey(ctx)
	if err != nil {
		return nil, err
	}
	client := &xacme.Client{
		Key:          key,
		DirectoryURL: i.Directory,
		UserAgent:    "meridian/" + proto.Version(),
	}
	_, err = client.Register(ctx, &xacme.Account{}, xacme.AcceptTOS)
	if err != nil && !errors.Is(err, xacme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("register with the CA: %w", err)
	}
	i.client = client
	return client, nil
}

func (i *Issuer) accountKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	kept, err := vault.GetSecret(ctx, i.Store.Read(), i.Vault, vault.SecretACMEAccountKey)
	if err != nil {
		return nil, err
	}
	if kept != "" {
		block, _ := pem.Decode([]byte(kept))
		if block == nil {
			return nil, errors.New("the ACME account key isn't PEM")
		}
		return x509.ParseECPrivateKey(block.Bytes)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	encoded := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	tx, err := i.Store.Shared(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	if err := vault.PutSecret(ctx, tx, i.Vault, vault.SecretACMEAccountKey, encoded, time.Now()); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return key, nil
}

func (i *Issuer) exec(ctx context.Context, sql string, args ...any) error {
	tx, err := i.Store.Shared(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CheckNow has the issuer look at name again at once, from the start: a person fixed its DNS. A
// certificate issued and renewing fine is left alone, so asking again orders no duplicate.
func CheckNow(ctx context.Context, db store.DB, name string, now time.Time) error {
	_, err := db.Exec(ctx,
		`UPDATE certificates SET state = CASE WHEN chain_pem IS NULL THEN 'waiting_for_dns' ELSE 'issued' END,
		   attempts = 0, first_failed_at = NULL, retry_after = NULL, next_try_at = $2, updated_at = $2
		 WHERE name = $1 AND (state <> 'issued' OR last_error IS NOT NULL)`, name, now)
	return err
}
