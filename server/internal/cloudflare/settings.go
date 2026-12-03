package cloudflare

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretToken is the global secret the API token is sealed as.
const secretToken = "cloudflare_api_token"

// ErrNotConnected is Load's answer before Cloudflare was connected.
var ErrNotConnected = errors.New("cloudflare: not connected")

// Settings is how Meridian reaches Cloudflare: its API token, and the zone
// services' domains are made in.
type Settings struct {
	Token, AccountID, ZoneID, ZoneName string
}

// Load opens the settings: ErrNotConnected before Cloudflare was connected,
// or without a vault to open the token with.
func Load(ctx context.Context, st *store.Store, v *vault.Vault) (Settings, error) {
	if v == nil {
		return Settings{}, ErrNotConnected
	}
	q := db.New(st.ReadDB())
	row, err := q.GetCloudflare(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, ErrNotConnected
	} else if err != nil {
		return Settings{}, err
	}
	sec, err := q.GetGlobalSecret(ctx, secretToken)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, ErrNotConnected
	} else if err != nil {
		return Settings{}, err
	}
	token, err := v.OpenGlobal(secretToken, sec.Nonce, sec.Ciphertext)
	if err != nil {
		return Settings{}, err
	}
	return Settings{Token: token, AccountID: row.AccountID, ZoneID: row.ZoneID, ZoneName: row.ZoneName}, nil
}

// ZoneName is the zone services' domains are made in; ok is false while
// Cloudflare isn't connected. It needs no vault.
func ZoneName(ctx context.Context, q *db.Queries) (string, bool, error) {
	row, err := q.GetCloudflare(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	return row.ZoneName, true, nil
}

// Connect checks token against Cloudflare by finding the zone named zone,
// then seals the token and keeps the zone and its account.
func Connect(ctx context.Context, st *store.Store, v *vault.Vault, c *Client, zone string, now time.Time) (Settings, error) {
	if v == nil {
		return Settings{}, errors.New("cloudflare: keeping the token needs MERIDIAN_SECRETS_KEY")
	}
	z, err := c.FindZone(ctx, zone)
	if err != nil {
		return Settings{}, err
	}
	s := Settings{Token: c.Token, AccountID: z.Account.ID, ZoneID: z.ID, ZoneName: strings.ToLower(z.Name)}
	nonce, ct, err := v.SealGlobal(secretToken, s.Token)
	if err != nil {
		return Settings{}, err
	}
	at := store.Time{Time: now}
	err = st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.PutGlobalSecret(ctx, db.PutGlobalSecretParams{Name: secretToken, Nonce: nonce, Ciphertext: ct, UpdatedAt: at}); err != nil {
			return err
		}
		return q.PutCloudflare(ctx, db.PutCloudflareParams{AccountID: s.AccountID, ZoneID: s.ZoneID, ZoneName: s.ZoneName, UpdatedAt: at})
	})
	return s, err
}

// maxLabel is the longest DNS label.
const maxLabel = 63

// AssignDomain gives service id the domain <service>-<project>.<zone>, or,
// when another service has that one, the same with 4 random hex digits
// added, and stores it.
func AssignDomain(ctx context.Context, q *db.Queries, id int64, service, project, zone string, now time.Time) (string, error) {
	label := service + "-" + project
	for try := 0; try < 20; try++ {
		if try > 0 {
			b := make([]byte, 2)
			if _, err := rand.Read(b); err != nil {
				return "", err
			}
			base := service + "-" + project
			if len(base) > maxLabel-5 {
				base = strings.TrimRight(base[:maxLabel-5], "-")
			}
			label = base + "-" + hex.EncodeToString(b)
		}
		domain := sql.NullString{String: label + "." + zone, Valid: true}
		taken, err := q.DomainTaken(ctx, db.DomainTakenParams{Domain: domain, ID: id})
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}
		return domain.String, q.SetServiceDomain(ctx, db.SetServiceDomainParams{Domain: domain, UpdatedAt: store.Time{Time: now}, ID: id})
	}
	return "", fmt.Errorf("cloudflare: no free domain for %s-%s", service, project)
}

// InZone says whether domain is a name in zone.
func InZone(domain, zone string) bool {
	return strings.HasSuffix(domain, "."+zone)
}
