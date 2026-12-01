// Package auth is Meridian's sign-in core: users, sessions, the first-run
// setup code, the session cookie signature and the login rate limiter.
package auth

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
)

// DeriveKey returns n bytes of HKDF-SHA256 output, with no salt, for secret
// and info.
func DeriveKey(secret, info string, n int) []byte {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, info, n)
	if err != nil {
		// Only a length beyond 255 hash blocks can fail; callers pass constants.
		panic("auth: derive key: " + err.Error())
	}
	return key
}

// SetupCode is the code that opens first run: 20 hex characters derived from
// the secret, so it needs no storage.
func SetupCode(secret string) string {
	return hex.EncodeToString(DeriveKey(secret, "meridian first run", 10))
}

// Signer signs and verifies the session cookie value.
type Signer struct{ key []byte }

// NewSigner returns a Signer keyed from secret.
func NewSigner(secret string) Signer {
	return Signer{key: DeriveKey(secret, "meridian session cookie", 32)}
}

func (s Signer) mac(id string) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(id))
	return h.Sum(nil)
}

// Sign returns "<id>.<base64url(HMAC-SHA256(key, id))>".
func (s Signer) Sign(sessionID int64) string {
	id := strconv.FormatInt(sessionID, 10)
	return id + "." + base64.RawURLEncoding.EncodeToString(s.mac(id))
}

// Verify returns the session id in a value Sign produced.
func (s Signer) Verify(value string) (int64, bool) {
	idText, sig, found := strings.Cut(value, ".")
	if !found {
		return 0, false
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != idText {
		return 0, false
	}
	// Compare the text, not the decoded bytes: the decoder skips newlines and
	// ignores the last character's unused bits, so other spellings of the
	// same bytes would pass.
	want := base64.RawURLEncoding.EncodeToString(s.mac(idText))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return 0, false
	}
	return id, true
}
