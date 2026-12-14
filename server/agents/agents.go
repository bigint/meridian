// Package agents makes and finds the tokens agents sign in with.
package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// prefix makes a token found in a file or a log recognisable.
const prefix = "meridian_"

func storeError(op string, err error) error {
	return fmt.Errorf("%s agent token: %w", op, err)
}

// Token is an agent token's row; the token itself is kept only as its digest.
type Token struct {
	ID        uuid.UUID
	ServerID  *uuid.UUID
	RevokedAt *time.Time
	CreatedAt time.Time
}

// Digest is what the database keeps of a token: agent and session tokens alike.
func Digest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Generate is prefix and 26 random base32 characters: 128 bits.
func Generate(prefix string) string {
	return prefix + rand.Text()
}

// Create makes a new token: its row, and the token to hand out once.
func Create(ctx context.Context, db store.DB, now time.Time) (Token, string, error) {
	token := Generate(prefix)
	var row Token
	err := db.QueryRow(ctx,
		`INSERT INTO agent_tokens (digest, created_at, updated_at)
         VALUES ($1, $2, $3)
         RETURNING id, server_id, revoked_at, created_at`,
		Digest(token), now, now,
	).Scan(&row.ID, &row.ServerID, &row.RevokedAt, &row.CreatedAt)
	if err != nil {
		return Token{}, "", storeError("create", err)
	}
	return row, token, nil
}

// Find looks a live token up by its digest; nil when there is none. It only reads, so a request
// never waits behind the write lock to authenticate.
func Find(ctx context.Context, db store.DB, token string) (*Token, error) {
	return one(ctx, db, "find",
		`SELECT id, server_id, revoked_at, created_at
         FROM agent_tokens WHERE digest = $1 AND revoked_at IS NULL`,
		Digest(token))
}

// Get reads a token's row by its id, revoked or not; nil when there is none.
func Get(ctx context.Context, db store.DB, id uuid.UUID) (*Token, error) {
	return one(ctx, db, "get",
		`SELECT id, server_id, revoked_at, created_at
         FROM agent_tokens WHERE id = $1`,
		id)
}

func one(ctx context.Context, db store.DB, op string, query string, arg any) (*Token, error) {
	var row Token
	err := db.QueryRow(ctx, query, arg).Scan(&row.ID, &row.ServerID, &row.RevokedAt, &row.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, storeError(op, err)
	}
	return &row, nil
}
