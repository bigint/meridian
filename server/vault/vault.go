// Package vault seals the secrets Meridian keeps.
//
// AES-256-GCM; the AAD binds each value to its [Binding], so a value copied elsewhere fails to open.
// A sealed value is the 12-byte nonce, then the ciphertext and its tag.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
)

const nonceSize = 12

var (
	errTooShort    = errors.New("vault: sealed value too short")
	errDoesNotOpen = errors.New("vault: value does not open")
	errDoesNotSeal = errors.New("vault: value does not seal")
)

// Binding is where a value belongs. Its text is the AAD.
type Binding struct {
	text string
}

func (b Binding) String() string {
	return b.text
}

// bindingGlobal is one of the install's own secrets.
func bindingGlobal(secret Secret) Binding {
	return Binding{text: "global/" + string(secret)}
}

// BindingVariable is a service's variable.
func BindingVariable(service uuid.UUID, name string) Binding {
	return Binding{text: fmt.Sprintf("for/service/%s/variable/%s", service, name)}
}

// BindingDeployment is a deployment's variables.
func BindingDeployment(service uuid.UUID) Binding {
	return Binding{text: fmt.Sprintf("for/service/%s/deployment", service)}
}

// BindingRegistry is a service's registry password.
func BindingRegistry(service uuid.UUID) Binding {
	return Binding{text: fmt.Sprintf("for/service/%s/registry", service)}
}

// BindingTunnelToken is the Cloudflare tunnel's token.
var BindingTunnelToken = Binding{text: "for/tunnel/1/token"}

// BindingNotification is a notification channel's secret.
func BindingNotification(kind string) Binding {
	return Binding{text: fmt.Sprintf("for/notification/%s/secret", kind)}
}

// bindingKeyCheck is the value that proves the key.
var bindingKeyCheck = Binding{text: "for/account/1/key-check"}

// Vault seals and opens with one key.
type Vault struct {
	cipher cipher.AEAD
}

// New returns a Vault that seals with key.
func New(key [32]byte) *Vault {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		// A 32-byte key is always an AES-256 key.
		panic(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &Vault{cipher: gcm}
}

// String never shows the key.
func (v *Vault) String() string {
	return "Vault"
}

// Seal seals value for binding, under a fresh random nonce.
func (v *Vault) Seal(binding Binding, value []byte) ([]byte, error) {
	nonce := make([]byte, nonceSize, nonceSize+len(value)+v.cipher.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errDoesNotSeal
	}
	return v.cipher.Seal(nonce, nonce, value, []byte(binding.String())), nil
}

// Open opens a value sealed for binding.
func (v *Vault) Open(binding Binding, sealed []byte) ([]byte, error) {
	if len(sealed) < nonceSize {
		return nil, errTooShort
	}
	nonce := sealed[:nonceSize]
	ciphertext := sealed[nonceSize:]
	value, err := v.cipher.Open(nil, nonce, ciphertext, []byte(binding.String()))
	if err != nil {
		return nil, errDoesNotOpen
	}
	return value, nil
}

// SealString seals text.
func (v *Vault) SealString(binding Binding, value string) ([]byte, error) {
	return v.Seal(binding, []byte(value))
}

// OpenString opens a value that must be UTF-8 text.
func (v *Vault) OpenString(binding Binding, sealed []byte) (string, error) {
	value, err := v.Open(binding, sealed)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(value) {
		return "", errDoesNotOpen
	}
	return string(value), nil
}
