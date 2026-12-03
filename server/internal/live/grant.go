package live

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// GrantLasts is how long a grant reads: one page load isn't a way to read for good.
const GrantLasts = 12 * time.Hour

// Grants sign what a page may stream: a grant names its reader and exactly
// the subjects the page shows, so it can't be passed on or widened.
type Grants struct {
	Key []byte // derived from MERIDIAN_SECRET_KEY
	Now func() time.Time
}

// NewGrants derives the grants' key from the install's secret.
func NewGrants(secret string, now func() time.Time) *Grants {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("meridian live grants"))
	return &Grants{Key: m.Sum(nil), Now: now}
}

type grantBody struct {
	User    int64    `json:"u"`
	Subject []string `json:"s"`
	Expires int64    `json:"e"`
}

// Grant is a signed grant for user to read subject, such as ["logs", "4", "9"].
func (g *Grants) Grant(user int64, subject ...string) string {
	body, _ := json.Marshal(grantBody{User: user, Subject: subject, Expires: g.Now().Add(GrantLasts).Unix()})
	payload := base64.RawURLEncoding.EncodeToString(body)
	return payload + "." + g.sign(payload)
}

func (g *Grants) sign(payload string) string {
	m := hmac.New(sha256.New, g.Key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Verify returns the subject grant signs for user, if it is genuine and current.
func (g *Grants) Verify(grant string, user int64) ([]string, bool) {
	payload, sig, ok := strings.Cut(grant, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(g.sign(payload))) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, false
	}
	var body grantBody
	if json.Unmarshal(raw, &body) != nil || body.User != user || g.Now().Unix() >= body.Expires {
		return nil, false
	}
	return body.Subject, true
}
