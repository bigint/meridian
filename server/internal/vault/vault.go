// Package vault encrypts secret values before Meridian stores them, so the
// database holds only ciphertext. The key comes from MERIDIAN_SECRETS_KEY.
//
// Each value is sealed with AES-256-GCM under a fresh random 12-byte nonce.
// The additional authenticated data is "<projectID>/<name>", so a ciphertext
// only opens for the project and secret name it was sealed for. Moving a row
// to another project or renaming it makes Open fail, rather than handing one
// project's value to another.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// KeySize is the key length in bytes: AES-256.
const KeySize = 32

// Vault seals and opens secret values with one key.
type Vault struct {
	aead cipher.AEAD
}

// New returns a Vault for key, which must be 32 bytes.
func New(key []byte) (*Vault, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("vault key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault gcm: %w", err)
	}
	return &Vault{aead: aead}, nil
}

// Seal encrypts value for the secret name in projectID. It returns the nonce
// and the ciphertext, which together are what the database stores.
func (v *Vault) Seal(projectID int64, name, value string) (nonce, ciphertext []byte, err error) {
	nonce = make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("vault nonce: %w", err)
	}
	ciphertext = v.aead.Seal(nil, nonce, []byte(value), aad(projectID, name))
	return nonce, ciphertext, nil
}

// Open decrypts a value sealed by Seal for the same project and name. It fails
// if the key, the project, the name or the bytes differ from what was sealed.
func (v *Vault) Open(projectID int64, name string, nonce, ciphertext []byte) (string, error) {
	if len(nonce) != v.aead.NonceSize() {
		return "", errors.New("vault: bad nonce length")
	}
	plain, err := v.aead.Open(nil, nonce, ciphertext, aad(projectID, name))
	if err != nil {
		return "", errors.New("vault: value does not open")
	}
	return string(plain), nil
}

func aad(projectID int64, name string) []byte {
	return fmt.Appendf(nil, "%d/%s", projectID, name)
}
