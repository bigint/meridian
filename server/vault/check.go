package vault

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/bigint/meridian/server/store"
)

// check is the value sealed under the key, so a wrong key fails at start rather than on every
// secret later.
var check = []byte("meridian secrets key")

// ErrWrongKey is the key not opening what the records hold; serve exits with the config code on it.
var ErrWrongKey = errors.New(
	"MERIDIAN_SECRETS_KEY is not the key these records were sealed with: " +
		"restore the key that was in /etc/meridian/meridian.env",
)

func keyCheckError(err error) error {
	return fmt.Errorf("check MERIDIAN_SECRETS_KEY: %w", err)
}

// CheckKey opens the check value the records hold, or seals one when there is none yet.
func CheckKey(ctx context.Context, s *store.Store, v *Vault) error {
	var sealed []byte
	err := s.Read().QueryRow(ctx, "SELECT secrets_key_check FROM account WHERE id = 1").Scan(&sealed)
	if err != nil {
		return keyCheckError(err)
	}
	if sealed != nil {
		value, err := v.Open(bindingKeyCheck, sealed)
		if err != nil || !bytes.Equal(value, check) {
			return ErrWrongKey
		}
		return nil
	}
	sealed, err = v.Seal(bindingKeyCheck, check)
	if err != nil {
		return ErrWrongKey
	}
	tx, err := s.Write(ctx)
	if err != nil {
		return keyCheckError(err)
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx,
		"UPDATE account SET secrets_key_check = $1 WHERE id = 1 AND secrets_key_check IS NULL",
		sealed)
	if err != nil {
		return keyCheckError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return keyCheckError(err)
	}
	return nil
}
