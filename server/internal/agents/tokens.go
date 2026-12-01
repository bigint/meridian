// Package agents holds the bearer tokens agents report with. Only a token's
// SHA-256 digest is stored; the token itself is shown once, when it is made.
// It is a port of the Rails AgentToken model.
package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// Prefix starts every token, so one found in a file or a log is recognisable.
	Prefix = "meridian_"
	// TouchEvery is how often last_used_at may move: every snapshot authenticates.
	TouchEvery = time.Minute

	alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz" // base58, as Rails' SecureRandom.base58
	length   = 40
)

// ErrNotFound is a token id that doesn't exist.
var ErrNotFound = errors.New("agent token not found")

// Digest is the stored form of a token.
func Digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// New makes a token: the prefix and 40 base58 characters.
func New() (string, error) {
	b := make([]byte, length)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("make agent token: %w", err)
		}
		b[i] = alphabet[n.Int64()]
	}
	return Prefix + string(b), nil
}

// Create stores a new token's digest and returns the row and the token,
// which is never stored and can't be shown again.
func Create(ctx context.Context, q *db.Queries, label string, fleet bool, now time.Time) (db.AgentToken, string, error) {
	token, err := New()
	if err != nil {
		return db.AgentToken{}, "", err
	}
	row, err := q.CreateAgentToken(ctx, db.CreateAgentTokenParams{
		Label: label, Digest: Digest(token), Fleet: fleet,
		CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
	})
	if err != nil {
		return db.AgentToken{}, "", fmt.Errorf("create agent token: %w", err)
	}
	return row, token, nil
}

// Find returns the active token a bearer value names, or false. It only
// reads: last_used_at is moved when the snapshot is applied, so the request
// path never waits for the database's one writer.
func Find(ctx context.Context, q *db.Queries, token string) (db.AgentToken, bool, error) {
	if token == "" {
		return db.AgentToken{}, false, nil
	}
	row, err := q.GetActiveAgentTokenByDigest(ctx, Digest(token))
	if errors.Is(err, sql.ErrNoRows) {
		return db.AgentToken{}, false, nil
	}
	if err != nil {
		return db.AgentToken{}, false, fmt.Errorf("find agent token: %w", err)
	}
	return row, true, nil
}

// Touch moves last_used_at when it is unset or older than TouchEvery.
func Touch(ctx context.Context, q *db.Queries, row db.AgentToken, now time.Time) error {
	if row.LastUsedAt.Valid && now.Sub(row.LastUsedAt.Time.Time) < TouchEvery {
		return nil
	}
	t := store.Time{Time: now}
	if err := q.TouchAgentToken(ctx, db.TouchAgentTokenParams{LastUsedAt: store.NullTime{Time: t, Valid: true}, UpdatedAt: t, ID: row.ID}); err != nil {
		return fmt.Errorf("touch agent token: %w", err)
	}
	return nil
}

// Revoke marks a token revoked. It returns false when the token was already
// revoked, and ErrNotFound when there is no such token.
func Revoke(ctx context.Context, q *db.Queries, id int64, now time.Time) (db.AgentToken, bool, error) {
	row, err := q.GetAgentToken(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return db.AgentToken{}, false, ErrNotFound
	}
	if err != nil {
		return db.AgentToken{}, false, fmt.Errorf("revoke agent token: %w", err)
	}
	t := store.Time{Time: now}
	n, err := q.RevokeAgentToken(ctx, db.RevokeAgentTokenParams{RevokedAt: store.NullTime{Time: t, Valid: true}, UpdatedAt: t, ID: id})
	if err != nil {
		return db.AgentToken{}, false, fmt.Errorf("revoke agent token: %w", err)
	}
	return row, n > 0, nil
}
