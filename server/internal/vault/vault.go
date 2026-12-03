// Package vault encrypts secret values before Meridian stores them, so the
// database holds only ciphertext. The key comes from MERIDIAN_SECRETS_KEY.
//
// Each value is sealed with AES-256-GCM under a fresh random 12-byte nonce.
// The additional authenticated data is "<projectID>/<name>", so a ciphertext
// only opens for the project and secret name it was sealed for. Moving a row
// to another project or renaming it makes Open fail, rather than handing one
// project's value to another.
//
// Meridian's own secrets, which belong to no project, are sealed by SealGlobal
// with the AAD "global/<name>". A project's AAD starts with its numeric id, so
// a global secret never opens as a project's value, nor one as the other.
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

// SealGlobal encrypts value for Meridian's own secret name, which belongs to
// no project.
func (v *Vault) SealGlobal(name, value string) (nonce, ciphertext []byte, err error) {
	return v.seal(globalAAD(name), value)
}

// OpenGlobal decrypts a value sealed by SealGlobal for the same name.
func (v *Vault) OpenGlobal(name string, nonce, ciphertext []byte) (string, error) {
	return v.open(globalAAD(name), nonce, ciphertext)
}

// Seal encrypts value for the secret name in projectID. It returns the nonce
// and the ciphertext, which together are what the database stores.
func (v *Vault) Seal(projectID int64, name, value string) (nonce, ciphertext []byte, err error) {
	return v.seal(aad(projectID, name), value)
}

// Open decrypts a value sealed by Seal for the same project and name. It fails
// if the key, the project, the name or the bytes differ from what was sealed.
func (v *Vault) Open(projectID int64, name string, nonce, ciphertext []byte) (string, error) {
	return v.open(aad(projectID, name), nonce, ciphertext)
}

// SealFor encrypts value bound to purpose, such as "service/7/deployment".
// Its AAD has a prefix of its own, so it never opens as a project or global
// secret, nor they as it.
func (v *Vault) SealFor(purpose, value string) (nonce, ciphertext []byte, err error) {
	return v.seal(purposeAAD(purpose), value)
}

// OpenFor decrypts a value SealFor sealed for the same purpose.
func (v *Vault) OpenFor(purpose string, nonce, ciphertext []byte) (string, error) {
	return v.open(purposeAAD(purpose), nonce, ciphertext)
}

func (v *Vault) seal(ad []byte, value string) (nonce, ciphertext []byte, err error) {
	nonce = make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("vault nonce: %w", err)
	}
	return nonce, v.aead.Seal(nil, nonce, []byte(value), ad), nil
}

func (v *Vault) open(ad, nonce, ciphertext []byte) (string, error) {
	if len(nonce) != v.aead.NonceSize() {
		return "", errors.New("vault: bad nonce length")
	}
	plain, err := v.aead.Open(nil, nonce, ciphertext, ad)
	if err != nil {
		return "", errors.New("vault: value does not open")
	}
	return string(plain), nil
}

func aad(projectID int64, name string) []byte {
	return fmt.Appendf(nil, "%d/%s", projectID, name)
}

func globalAAD(name string) []byte {
	return []byte("global/" + name)
}

func purposeAAD(purpose string) []byte {
	return []byte("for/" + purpose)
}
