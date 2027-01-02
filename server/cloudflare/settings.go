package cloudflare

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

type settings struct {
	Token     string
	AccountID string
}

// load is the saved token and its account; nil until a token is saved. The token and the account
// are saved together and deleted together.
func load(ctx context.Context, s *store.Store, v *vault.Vault) (*settings, error) {
	token, err := token(ctx, s, v)
	if err != nil || token == "" {
		return nil, err
	}
	var account string
	err = s.Read().QueryRow(ctx, "SELECT account_id FROM cloudflare WHERE id = 1").Scan(&account)
	if err != nil {
		return nil, storeError(err)
	}
	return &settings{Token: token, AccountID: account}, nil
}

// checkAndKeep keeps the token once its zones are all in one account: a tunnel serves only
// its own account's zones.
func checkAndKeep(ctx context.Context, s *store.Store, v *vault.Vault, cf *client, token string, now time.Time) error {
	zones, err := cf.listZones(ctx)
	if err != nil {
		return err
	}
	if len(zones) == 0 {
		return refused("the token can't see any zone: give it Zone · Zone · Read")
	}
	first := zones[0]
	accounts := map[string]string{}
	for _, z := range zones {
		accounts[z.Account.ID] = z.Account.Name
	}
	if len(accounts) > 1 {
		names := make([]string, 0, len(accounts))
		for _, name := range accounts {
			names = append(names, name)
		}
		slices.Sort(names)
		return refused(fmt.Sprintf(
			"the token sees zones in %d accounts (%s): give it one account's zones",
			len(names), strings.Join(names, ", ")))
	}
	tx, err := s.Write(ctx)
	if err != nil {
		return storeError(err)
	}
	defer tx.Rollback(context.Background())
	if err := vault.PutSecret(ctx, tx, v, vault.SecretCloudflareAPIToken, token, now); err != nil {
		return storeError(err)
	}
	if err := putAccount(ctx, tx, first.Account.ID, now); err != nil {
		return storeError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError(err)
	}
	return nil
}
