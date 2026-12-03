package cloudflare

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretToken is the global secret the API token is sealed as.
const secretToken = "cloudflare_api_token"

// ErrNotConnected is Load's answer while no token is saved.
var ErrNotConnected = errors.New("cloudflare: not connected")

// Settings is how Meridian reaches Cloudflare: its API token, and the
// account the token's zones are in, where the tunnel is made.
type Settings struct {
	Token, AccountID string
}

// Load opens the settings: ErrNotConnected while no token is saved, or
// without a vault to open it with.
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
	return Settings{Token: token, AccountID: row.AccountID}, nil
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

// refused is an error a person can act on, as Cloudflare would put it.
func refused(format string, args ...any) error {
	return &Error{Status: http.StatusUnprocessableEntity, Messages: []string{fmt.Sprintf(format, args...)}}
}

// SaveToken checks c's token by listing the zones it can see, then seals
// it with the account they are in. A tunnel serves only its own account's
// zones, so the zones must all be in one. It returns the account's name.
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
	accounts := map[string]string{}
	for _, z := range zones {
		accounts[z.Account.ID] = z.Account.Name
	}
	if len(accounts) > 1 {
		names := make([]string, 0, len(accounts))
		for _, name := range accounts {
			names = append(names, name)
		}
		sort.Strings(names)
		return "", refused("the token sees zones in %d accounts (%s): give it one account's zones", len(names), strings.Join(names, ", "))
	}
	account := zones[0].Account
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
		return q.PutCloudflare(ctx, db.PutCloudflareParams{AccountID: account.ID, UpdatedAt: at})
	})
	return account.Name, err
}

// ZoneFor is the zone domain is a name in, the longest when several are:
// the zone itself, or a name under it.
func ZoneFor(zones []Zone, domain string) (Zone, bool) {
	var best Zone
	found := false
	for _, z := range zones {
		name := strings.ToLower(z.Name)
		if (domain == name || strings.HasSuffix(domain, "."+name)) && len(name) > len(best.Name) {
			best, found = z, true
		}
	}
	return best, found
}
