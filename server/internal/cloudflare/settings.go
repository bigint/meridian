package cloudflare

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretToken is the global secret the API token is sealed as.
const secretToken = "cloudflare_api_token"

// ErrNotConnected is Load's answer while the token or the zone is missing.
var ErrNotConnected = errors.New("cloudflare: not connected")

// ErrNoToken is SetZone's answer before the API token was saved.
var ErrNoToken = errors.New("cloudflare: no API token")

// Settings is how Meridian reaches Cloudflare: its API token, and the zone
// the domains Meridian makes for services go in.
type Settings struct {
	Token, AccountID, ZoneID, ZoneName string
}

// Load opens the settings: ErrNotConnected while the token or the zone is
// missing, or without a vault to open the token with.
func Load(ctx context.Context, st *store.Store, v *vault.Vault) (Settings, error) {
	token, ok, err := Token(ctx, st, v)
	if err != nil {
		return Settings{}, err
	}
	if !ok {
		return Settings{}, ErrNotConnected
	}
	row, err := db.New(st.ReadDB()).GetCloudflare(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, ErrNotConnected
	} else if err != nil {
		return Settings{}, err
	}
	return Settings{Token: token, AccountID: row.AccountID, ZoneID: row.ZoneID, ZoneName: row.ZoneName}, nil
}

// Token opens the API token; ok is false while none is saved.
func Token(ctx context.Context, st *store.Store, v *vault.Vault) (string, bool, error) {
	if v == nil {
		return "", false, nil
	}
	sec, err := db.New(st.ReadDB()).GetGlobalSecret(ctx, secretToken)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	token, err := v.OpenGlobal(secretToken, sec.Nonce, sec.Ciphertext)
	return token, err == nil, err
}

// HasToken says whether an API token is saved. It needs no vault.
func HasToken(ctx context.Context, q *db.Queries) (bool, error) {
	_, err := q.GetGlobalSecret(ctx, secretToken)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ZoneName is the zone the domains Meridian makes go in; ok is false while
// none is set. It needs no vault.
func ZoneName(ctx context.Context, q *db.Queries) (string, bool, error) {
	row, err := q.GetCloudflare(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	return row.ZoneName, true, nil
}

// refused is an error a person can act on, as Cloudflare would put it.
func refused(format string, args ...any) error {
	return &Error{Status: http.StatusUnprocessableEntity, Messages: []string{fmt.Sprintf(format, args...)}}
}

// SaveToken checks c's token by listing the zones it can see, then seals
// it. The zone in use must be one of them; with none set yet and only one
// to see, that one is set. It returns the zone in use, "" when it still
// needs setting.
func SaveToken(ctx context.Context, st *store.Store, v *vault.Vault, c *Client, now time.Time) (string, error) {
	if v == nil {
		return "", errors.New("cloudflare: keeping the token needs MERIDIAN_SECRETS_KEY")
	}
	zones, err := c.ListZones(ctx)
	if err != nil {
		return "", err
	}
	if len(zones) == 0 {
		return "", refused("the token can't see any zone: give it Zone · Zone · Read")
	}
	q := db.New(st.ReadDB())
	current, set, err := ZoneName(ctx, q)
	if err != nil {
		return "", err
	}
	var zone *Zone
	switch {
	case set:
		z, ok := ZoneNamed(zones, current)
		if !ok {
			return "", refused("the token can't see %s, the zone CLOUDFLARE_ZONE names", current)
		}
		zone = &z
	case len(zones) == 1:
		zone = &zones[0]
	}
	nonce, ct, err := v.SealGlobal(secretToken, c.Token)
	if err != nil {
		return "", err
	}
	at := store.Time{Time: now}
	err = st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.PutGlobalSecret(ctx, db.PutGlobalSecretParams{Name: secretToken, Nonce: nonce, Ciphertext: ct, UpdatedAt: at}); err != nil {
			return err
		}
		if zone == nil {
			return nil
		}
		return q.PutCloudflare(ctx, db.PutCloudflareParams{AccountID: zone.Account.ID, ZoneID: zone.ID, ZoneName: strings.ToLower(zone.Name), UpdatedAt: at})
	})
	if err != nil || zone == nil {
		return "", err
	}
	return strings.ToLower(zone.Name), nil
}

// SetZone sets the zone the domains Meridian makes go in, which the saved
// token must see.
func SetZone(ctx context.Context, st *store.Store, v *vault.Vault, c *Client, zone string, now time.Time) error {
	z, err := c.FindZone(ctx, zone)
	if err != nil {
		return err
	}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).PutCloudflare(ctx, db.PutCloudflareParams{
			AccountID: z.Account.ID, ZoneID: z.ID, ZoneName: strings.ToLower(z.Name), UpdatedAt: store.Time{Time: now},
		})
	})
}

// ZoneNamed is the zone named name among zones.
func ZoneNamed(zones []Zone, name string) (Zone, bool) {
	for _, z := range zones {
		if strings.EqualFold(z.Name, name) {
			return z, true
		}
	}
	return Zone{}, false
}

// ZoneFor is the zone domain is a name in, the longest when several are:
// the zone itself, or a name under it.
func ZoneFor(zones []Zone, domain string) (Zone, bool) {
	var best Zone
	found := false
	for _, z := range zones {
		name := strings.ToLower(z.Name)
		if (domain == name || InZone(domain, name)) && len(name) > len(best.Name) {
			best, found = z, true
		}
	}
	return best, found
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
		taken, err := q.DomainTaken(ctx, db.DomainTakenParams{Domain: domain, ID: id, Name: domain.String})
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

// InZone says whether domain is a name under zone.
func InZone(domain, zone string) bool {
	return strings.HasSuffix(domain, "."+zone)
}
