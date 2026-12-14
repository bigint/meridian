// Package cloudflare keeps the fleet's one Cloudflare tunnel and the DNS records that point the
// services' domains at it. The API token's zones must all be in one account, where the tunnel is
// made.
package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// origin is the proxy's tunnel listener, which trusts the connector's forwarded headers
// and routes by Host.
const origin = "http://meridian-proxy:8080"
const every = 30 * time.Second

// Error is Cloudflare's refusal. Its messages are Cloudflare's own and never carry the token.
type Error struct {
	Status   int
	Messages []string
}

func refused(message string) *Error {
	return &Error{Status: 422, Messages: []string{message}}
}

func (e *Error) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("Cloudflare answered %d", e.Status)
	}
	return "Cloudflare: " + strings.Join(e.Messages, "; ")
}

// Errors talking to Cloudflare. A refusal is an *Error (errors.As); the rest are wrapped with
// what failed.
func httpError(err error) error {
	return fmt.Errorf("cloudflare: can't be reached: %w", err)
}

func readError(err error) error {
	return fmt.Errorf("cloudflare: the answer couldn't be read: %w", err)
}

func resultError(err error) error {
	return fmt.Errorf("cloudflare: the answer's result couldn't be read: %w", err)
}

// storeError is a store or secrets failure.
func storeError(err error) error {
	return fmt.Errorf("cloudflare: %w", err)
}

// notFound is a 404 in Cloudflare's own envelope, with its errors, not one from anything on the way.
func notFound(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Status == 404 && len(refusal.Messages) > 0
}

// Cloudflare sends `null` for empty strings and lists; JSON null reads as the zero value.
type zone struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Account zoneAccount `json:"account"`
}

type zoneAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// zoneFor is the longest zone the domain is in, when several match; of equally long ones, the last.
func zoneFor(zones []zone, domain string) (zone, bool) {
	var best zone
	found := false
	for _, z := range zones {
		name := strings.ToLower(z.Name)
		if domain != name && !strings.HasSuffix(domain, "."+name) {
			continue
		}
		if !found || len(z.Name) >= len(best.Name) {
			best = z
			found = true
		}
	}
	return best, found
}

func tunnelTarget(tunnelID string) string {
	return tunnelID + ".cfargotunnel.com"
}

// token is the saved API token; "" when there is none.
func token(ctx context.Context, s *store.Store, v *vault.Vault) (string, error) {
	token, err := vault.GetSecret(ctx, s.Read(), v, vault.SecretCloudflareAPIToken)
	if err != nil {
		return "", storeError(err)
	}
	return token, nil
}

// HasToken is whether an API token is saved.
func HasToken(ctx context.Context, db store.DB) (bool, error) {
	ok, err := vault.HasSecret(ctx, db, vault.SecretCloudflareAPIToken)
	if err != nil {
		return false, storeError(err)
	}
	return ok, nil
}

// Status is what the leader's last pass found.
type Status struct {
	Problems []string          `json:"problems"`
	Domains  map[string]string `json:"domains"`
	// The tunnel each domain's record points at.
	Targets map[string]string `json:"targets"`
	// Served with no record of Meridian's: someone else, such as Cloudflare for SaaS, sends them to
	// the tunnel. Sorted, each once.
	Outside []string `json:"outside"`
}

func (s Status) Equal(other Status) bool {
	return slices.Equal(s.Problems, other.Problems) &&
		maps.Equal(s.Domains, other.Domains) &&
		maps.Equal(s.Targets, other.Targets) &&
		slices.Equal(s.Outside, other.Outside)
}

// sortedKeys is a map's keys in order; empty, not nil, for an empty map.
func sortedKeys[V any](m map[string]V) []string {
	keys := slices.AppendSeq(make([]string, 0, len(m)), maps.Keys(m))
	slices.Sort(keys)
	return keys
}
