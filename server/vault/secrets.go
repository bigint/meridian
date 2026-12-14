package vault

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// Secret is one of the install's own secrets, kept sealed in global_secrets under its name.
type Secret string

const (
	SecretCloudflareAPIToken Secret = "cloudflare_api_token"
	SecretGitHubAppKey       Secret = "github_app_key"
	SecretGitHubWebhook      Secret = "github_webhook_secret"
)

func secretReadError(secret Secret, err error) error {
	return fmt.Errorf("read the %s secret: %w", secret, err)
}

func secretWriteError(secret Secret, err error) error {
	return fmt.Errorf("write the %s secret: %w", secret, err)
}

func secretVaultError(secret Secret, err error) error {
	return fmt.Errorf("the %s secret: %w", secret, err)
}

// GetSecret reads and opens a secret; it is empty when the secret isn't set.
func GetSecret(ctx context.Context, db store.DB, v *Vault, secret Secret) (string, error) {
	var sealed []byte
	err := db.QueryRow(ctx, "SELECT value FROM global_secrets WHERE name = $1", string(secret)).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", secretReadError(secret, err)
	}
	value, err := v.OpenString(bindingGlobal(secret), sealed)
	if err != nil {
		return "", secretVaultError(secret, err)
	}
	return value, nil
}

// PutSecret seals and keeps a secret, replacing any value it had.
func PutSecret(ctx context.Context, db store.DB, v *Vault, secret Secret, value string, now time.Time) error {
	sealed, err := v.SealString(bindingGlobal(secret), value)
	if err != nil {
		return secretVaultError(secret, err)
	}
	_, err = db.Exec(ctx,
		`INSERT INTO global_secrets (name, value, updated_at) VALUES ($1, $2, $3)
         ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		string(secret), sealed, now)
	if err != nil {
		return secretWriteError(secret, err)
	}
	return nil
}

// DeleteSecret forgets a secret.
func DeleteSecret(ctx context.Context, db store.DB, secret Secret) error {
	if _, err := db.Exec(ctx, "DELETE FROM global_secrets WHERE name = $1", string(secret)); err != nil {
		return secretWriteError(secret, err)
	}
	return nil
}

// HasSecret says whether a secret is set.
func HasSecret(ctx context.Context, db store.DB, secret Secret) (bool, error) {
	var exists bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM global_secrets WHERE name = $1)", string(secret)).Scan(&exists)
	if err != nil {
		return false, secretReadError(secret, err)
	}
	return exists, nil
}
