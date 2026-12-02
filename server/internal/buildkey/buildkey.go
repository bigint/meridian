// Package buildkey keeps the SSH key Meridian reaches the build server with.
// Meridian makes the key itself, an ed25519 one, the first time it is needed,
// and keeps it sealed in the vault as the global secret build_ssh_key. Only
// the public half ever leaves this package as text: the private key is never
// logged, returned by the API or written to an event.
package buildkey

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// SecretName is the global secret the private key is sealed as.
const SecretName = "build_ssh_key"

// comment ends the public key's authorized_keys line, so a person reading the
// build server's authorized_keys can tell whose key it is.
const comment = "meridian"

// ErrNoVault is Get's error when MERIDIAN_SECRETS_KEY is unset: with nothing
// to seal the key with, Meridian has no build key.
var ErrNoVault = errors.New("buildkey: no vault to keep the key in")

// Get returns Meridian's build key: its public half as an authorized_keys
// line, and a signer for SSH. The first call makes the key and seals it; every
// later call opens the same one.
func Get(ctx context.Context, st *store.Store, v *vault.Vault) (publicKey string, signer ssh.Signer, err error) {
	if v == nil {
		return "", nil, ErrNoVault
	}
	row, err := db.New(st.ReadDB()).GetGlobalSecret(ctx, SecretName)
	if errors.Is(err, sql.ErrNoRows) {
		if err := create(ctx, st, v); err != nil {
			return "", nil, err
		}
		row, err = db.New(st.ReadDB()).GetGlobalSecret(ctx, SecretName)
	}
	if err != nil {
		return "", nil, fmt.Errorf("read the build key: %w", err)
	}
	pemText, err := v.OpenGlobal(SecretName, row.Nonce, row.Ciphertext)
	if err != nil {
		return "", nil, fmt.Errorf("open the build key: %w", err)
	}
	signer, err = ssh.ParsePrivateKey([]byte(pemText))
	if err != nil {
		// The parse error says nothing of the key's bytes, but it is not
		// passed on all the same.
		return "", nil, errors.New("the build key does not parse")
	}
	return authorizedKey(signer.PublicKey()), signer, nil
}

// create makes a key and seals it, unless another call stored one first.
func create(ctx context.Context, st *store.Store, v *vault.Vault) error {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("make the build key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return fmt.Errorf("encode the build key: %w", err)
	}
	nonce, sealed, err := v.SealGlobal(SecretName, string(pem.EncodeToMemory(block)))
	if err != nil {
		return fmt.Errorf("seal the build key: %w", err)
	}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := db.New(tx).InsertGlobalSecret(ctx, db.InsertGlobalSecretParams{
			Name: SecretName, Nonce: nonce, Ciphertext: sealed, UpdatedAt: store.Time{Time: time.Now().UTC()},
		})
		if err != nil {
			return fmt.Errorf("store the build key: %w", err)
		}
		return nil
	})
}

func authorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment
}
