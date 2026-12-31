package auth

// The database keeps only the token's SHA-256, so neither a copy of it nor a log line signs anyone in.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/store"
)

const (
	cookie      = "meridian_session"
	idleTimeout = 14 * 24 * time.Hour
	maxAge      = 90 * 24 * time.Hour
)

// So reading pages doesn't make every request a write.
const touchEvery = time.Hour

type Session struct {
	ID         uuid.UUID
	CreatedAt  time.Time
	LastUsedAt time.Time
}

func (s Session) expiresAt() time.Time {
	idle := s.LastUsedAt.Add(idleTimeout)
	oldest := s.CreatedAt.Add(maxAge)
	if idle.Before(oldest) {
		return idle
	}
	return oldest
}

// Token is a session's or a link's secret, shown once to the browser.
type Token struct {
	value string
}

func newToken() Token {
	bytes := make([]byte, 32)
	// crypto/rand does not fail on the systems Meridian runs on.
	_, _ = rand.Read(bytes)
	return Token{value: base64.RawURLEncoding.EncodeToString(bytes)}
}

// String leaves the token out.
func (t Token) String() string {
	return "Token(..)"
}

// StartSession records the sign-in with details, or not at all when they are nil: what led to it is
// recorded already.
func (a *Auth) StartSession(ctx context.Context, user User, details map[string]any) (Session, Token, error) {
	token := newToken()
	tokenDigest := agents.Digest(token.value)
	now := store.Now()
	tx, err := a.store.Write(ctx)
	if err != nil {
		return Session{}, Token{}, storeError("start session", err)
	}
	defer tx.Rollback(context.Background())
	var id uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO sessions (user_id, token_digest, created_at, last_used_at)
             VALUES ($1, $2, $3, $4) RETURNING id`,
		user.ID, tokenDigest, now, now).Scan(&id)
	if err != nil {
		return Session{}, Token{}, storeError("start session", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET last_seen_at = $1 WHERE id = $2", now, user.ID); err != nil {
		return Session{}, Token{}, storeError("start session", err)
	}
	if details != nil {
		err := audit.Record(ctx, tx, user.Actor(), "session.sign_in", audit.NewTarget("user", user.ID), details)
		if err != nil {
			return Session{}, Token{}, storeError("record sign-in", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, Token{}, storeError("start session", err)
	}
	return Session{ID: id, CreatedAt: now, LastUsedAt: now}, token, nil
}

// ResumeSession is the session the token is for, and its user; nil and nil when there is none
// or it expired.
func (a *Auth) ResumeSession(ctx context.Context, token string) (*Session, *User, error) {
	if token == "" {
		return nil, nil, nil
	}
	tokenDigest := agents.Digest(token)
	var session Session
	var user User
	err := a.store.Read().QueryRow(ctx,
		`SELECT sessions.id, sessions.user_id, sessions.created_at, sessions.last_used_at,
                    users.name, users.email_address, users.role
             FROM sessions JOIN users ON users.id = sessions.user_id
             WHERE sessions.token_digest = $1`,
		tokenDigest).Scan(&session.ID, &user.ID, &session.CreatedAt, &session.LastUsedAt,
		&user.Name, &user.EmailAddress, &user.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, storeError("find session", err)
	}

	now := store.Now()
	if now.After(session.expiresAt()) {
		return nil, nil, nil
	}
	if now.Sub(session.LastUsedAt) > touchEvery {
		if err := a.touchSession(ctx, session.ID, user.ID, now); err != nil {
			return nil, nil, err
		}
		session.LastUsedAt = now
	}
	return &session, &user, nil
}

func (a *Auth) touchSession(ctx context.Context, sessionID uuid.UUID, userID uuid.UUID, now time.Time) error {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return storeError("touch session", err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "UPDATE sessions SET last_used_at = $1 WHERE id = $2", now, sessionID); err != nil {
		return storeError("touch session", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET last_seen_at = $1 WHERE id = $2", now, userID); err != nil {
		return storeError("touch session", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError("touch session", err)
	}
	return nil
}

func (a *Auth) EndSession(ctx context.Context, user User, id uuid.UUID) error {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return storeError("end session", err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE id = $1", id); err != nil {
		return storeError("end session", err)
	}
	err = audit.Record(ctx, tx, user.Actor(), "session.sign_out", audit.NewTarget("user", user.ID), map[string]any{})
	if err != nil {
		return storeError("record sign-out", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError("end session", err)
	}
	return nil
}

func (a *Auth) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	now := store.Now()
	idleBefore := now.Add(-idleTimeout)
	startedBefore := now.Add(-maxAge)
	tx, err := a.store.Write(ctx)
	if err != nil {
		return 0, storeError("delete expired sessions", err)
	}
	defer tx.Rollback(context.Background())
	done, err := tx.Exec(ctx, "DELETE FROM sessions WHERE last_used_at < $1 OR created_at < $2",
		idleBefore, startedBefore)
	if err != nil {
		return 0, storeError("delete expired sessions", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, storeError("delete expired sessions", err)
	}
	return done.RowsAffected(), nil
}

// SessionCookie is never renewed: the server alone decides whether the session is still good.
func (a *Auth) SessionCookie(session Session, token Token) string {
	return (&http.Cookie{
		Name:     cookie,
		Value:    token.value,
		Path:     "/",
		Expires:  session.CreatedAt.Add(maxAge),
		HttpOnly: true,
		Secure:   a.https,
		SameSite: http.SameSiteLaxMode,
	}).String()
}

func (a *Auth) ClearedCookie() string {
	return (&http.Cookie{
		Name:     cookie,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.https,
		SameSite: http.SameSiteLaxMode,
	}).String()
}
