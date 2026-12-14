package auth

// A grant names its reader and exact subjects, so it can't be passed on or widened, and it lapses.

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
	"time"

	"github.com/google/uuid"
)

const grantLasts = 12 * time.Hour

// body is what a grant says, signed.
type body struct {
	User    uuid.UUID `json:"u"`
	Subject []string  `json:"s"`
	Expires int64     `json:"e"`
}

// Grants signs and checks grants with a key of its own, derived from the secret key.
type Grants struct {
	key [32]byte
}

// String leaves the key out.
func (g Grants) String() string {
	return "Grants"
}

func newGrants(secret string) Grants {
	return Grants{key: mac([]byte(secret), []byte("meridian live grants"))}
}

// Grant lets the user read the subjects for grantLasts.
func (g Grants) Grant(user uuid.UUID, subject []string, now time.Time) string {
	// A uuid, strings and an integer always marshal.
	raw, _ := json.Marshal(body{
		User:    user,
		Subject: append([]string{}, subject...),
		Expires: now.Add(grantLasts).Unix(),
	})
	payload := base64.RawURLEncoding.EncodeToString(raw)
	signature := g.sign(payload)
	return payload + "." + signature
}

// Verify is the grant's subjects, when it is the user's, signed with this key and not yet lapsed.
func (g Grants) Verify(grant string, user uuid.UUID, now time.Time) ([]string, bool) {
	payload, signature, ok := strings.Cut(grant, ".")
	if !ok {
		return nil, false
	}
	// Compare the text: a decoder forgives other spellings of the same bytes.
	want := g.sign(payload)
	if subtle.ConstantTimeCompare([]byte(signature), []byte(want)) != 1 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, false
	}
	var b body
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, false
	}
	if b.User != user || now.Unix() >= b.Expires {
		return nil, false
	}
	return b.Subject, true
}

func (g Grants) sign(payload string) string {
	mac := mac(g.key[:], []byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac[:])
}

func mac(key []byte, message []byte) [32]byte {
	m := hmac.New(sha256.New, key)
	m.Write(message)
	var out [32]byte
	copy(out[:], m.Sum(nil))
	return out
}
