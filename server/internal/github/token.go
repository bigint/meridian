package github

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretToken is the global secret a personal access token set in Settings
// is sealed as.
const secretToken = "github_token"

// CheckToken asks GitHub who token belongs to: their login, or an error a
// person can read. apiURL is GitHub's API, such as https://api.github.com/.
func CheckToken(ctx context.Context, client *http.Client, apiURL, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(apiURL, "/")+"/user", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("GitHub didn't answer; try again in a minute")
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return "", errors.New("GitHub doesn't know this token")
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(body, &user); err != nil || user.Login == "" {
		return "", errors.New("GitHub's answer had no user")
	}
	return user.Login, nil
}

// SaveToken seals token into global_secrets.
func SaveToken(ctx context.Context, st *store.Store, v *vault.Vault, token string, now time.Time) error {
	if v == nil {
		return errors.New("github: keeping the token needs MERIDIAN_SECRETS_KEY")
	}
	nonce, ct, err := v.SealGlobal(secretToken, token)
	if err != nil {
		return err
	}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).PutGlobalSecret(ctx, db.PutGlobalSecretParams{Name: secretToken, Nonce: nonce, Ciphertext: ct, UpdatedAt: store.Time{Time: now}})
	})
}

// LoadToken opens the token kept in settings: "" when there is none.
func LoadToken(ctx context.Context, st *store.Store, v *vault.Vault) (string, error) {
	if v == nil {
		return "", nil
	}
	row, err := db.New(st.ReadDB()).GetGlobalSecret(ctx, secretToken)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return v.OpenGlobal(secretToken, row.Nonce, row.Ciphertext)
}

// DeleteToken forgets the token kept in settings.
func DeleteToken(ctx context.Context, st *store.Store) error {
	return st.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).DeleteGlobalSecret(ctx, secretToken) })
}
