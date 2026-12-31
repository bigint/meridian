package auth

// Invites and reset links. Each rule is checked inside the write transaction that makes the change,
// with the actor's role read there too, so two requests at once can't both pass.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/store"
)

const linkTTL = 7 * 24 * time.Hour

// MakerAllows is a condition on a `user_links` row: the maker's say counts when the link is used,
// not only when it was made, so they must still be an Admin, and an Owner if the link is for an
// Owner.
const MakerAllows = `EXISTS (
            SELECT 1 FROM users maker
            WHERE maker.id = user_links.created_by AND maker.role IN ('owner', 'admin')
              AND (maker.role = 'owner'
                   OR NOT (user_links.role IS NOT DISTINCT FROM 'owner'
                           OR EXISTS (SELECT 1 FROM users target
                                      WHERE target.id = user_links.user_id AND target.role = 'owner'))))`

// adminRole is the actor as they are now; Admin or Owner, or refused.
func adminRole(ctx context.Context, tx store.Tx, userID uuid.UUID) (Role, error) {
	role, err := userRole(ctx, tx, userID)
	if errors.Is(err, ErrNoUser) || (err == nil && role < RoleAdmin) {
		return 0, &Refused{Message: NotAllowed}
	}
	return role, err
}

func userRole(ctx context.Context, tx store.Tx, userID uuid.UUID) (Role, error) {
	var role Role
	err := tx.QueryRow(ctx, "SELECT role FROM users WHERE id = $1", userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoUser
	}
	if err != nil {
		return 0, storeError("find user", err)
	}
	return role, nil
}

func recordAccept(ctx context.Context, tx store.Tx, user User, kind string, email string) error {
	action := "reset.accept"
	if kind == "invite" {
		action = "invite.accept"
	}
	err := audit.Record(ctx, tx, user.Actor(), action, audit.NewTarget("user", user.ID),
		map[string]any{"email": email})
	if err != nil {
		return storeError("record link", err)
	}
	return nil
}

func ownerCount(ctx context.Context, tx store.Tx) (int64, error) {
	var count int64
	err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role = 'owner'").Scan(&count)
	if err != nil {
		return 0, storeError("count owners", err)
	}
	return count, nil
}

// CreateInvite returns the token, shown once, and the email address it is for as Meridian keeps
// it.
func (a *Auth) CreateInvite(ctx context.Context, by User, email string, role Role) (string, string, error) {
	invalid := form.FieldErrors{}
	email = checkLogin(&invalid, email, "", true)
	if len(invalid) > 0 {
		return "", "", invalid
	}
	token := newToken()
	now := store.Now()
	tx, err := a.store.Write(ctx)
	if err != nil {
		return "", "", storeError("create invite", err)
	}
	defer tx.Rollback(context.Background())
	actor, err := adminRole(ctx, tx, by.ID)
	if err != nil {
		return "", "", err
	}
	if role == RoleOwner && actor != RoleOwner {
		return "", "", &Refused{Message: NotAllowed}
	}
	var hasUser bool
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE email_address = $1)", email).Scan(&hasUser)
	if err != nil {
		return "", "", storeError("find user", err)
	}
	if hasUser {
		return "", "", &Conflict{Message: "That email already has an account."}
	}
	// An expired invite, or one whose maker may no longer make it, makes way for a new one.
	_, err = tx.Exec(ctx,
		`DELETE FROM user_links WHERE kind = 'invite' AND email_address = $1
             AND (expires_at <= $2 OR NOT `+MakerAllows+`)`,
		email, now)
	if err != nil {
		return "", "", storeError("delete old invite", err)
	}
	var hasInvite bool
	err = tx.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM user_links WHERE kind = 'invite' AND email_address = $1)",
		email).Scan(&hasInvite)
	if err != nil {
		return "", "", storeError("find invite", err)
	}
	if hasInvite {
		return "", "", &Conflict{Message: "That email already has an invite."}
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO user_links (kind, token_digest, email_address, role, created_by, created_at, expires_at)
             VALUES ('invite', $1, $2, $3, $4, $5, $6) RETURNING id`,
		agents.Digest(token.value), email, role, by.ID, now, now.Add(linkTTL)).Scan(&id)
	if err != nil {
		return "", "", storeError("create invite", err)
	}
	err = audit.Record(ctx, tx, by.Actor(), "invite.create", audit.NewTarget("invite", id),
		map[string]any{"email": email, "role": role})
	if err != nil {
		return "", "", storeError("record invite", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", storeError("create invite", err)
	}
	return token.value, email, nil
}

func (a *Auth) RevokeInvite(ctx context.Context, by User, id uuid.UUID) error {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return storeError("revoke invite", err)
	}
	defer tx.Rollback(context.Background())
	var email string
	err = tx.QueryRow(ctx,
		"DELETE FROM user_links WHERE id = $1 AND kind = 'invite' RETURNING email_address", id).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoInvite
	}
	if err != nil {
		return storeError("revoke invite", err)
	}
	err = audit.Record(ctx, tx, by.Actor(), "invite.revoke", audit.NewTarget("invite", id),
		map[string]any{"email": email})
	if err != nil {
		return storeError("record invite", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError("revoke invite", err)
	}
	return nil
}

// CreateResetLink returns the link's token, shown once, and the email address of the user it is
// for. Only an Owner may make one for an Owner, or an Admin could take their account.
func (a *Auth) CreateResetLink(ctx context.Context, by User, userID uuid.UUID) (string, string, error) {
	token := newToken()
	now := store.Now()
	tx, err := a.store.Write(ctx)
	if err != nil {
		return "", "", storeError("create reset link", err)
	}
	defer tx.Rollback(context.Background())
	actor, err := adminRole(ctx, tx, by.ID)
	if err != nil {
		return "", "", err
	}
	var email string
	var role Role
	err = tx.QueryRow(ctx, "SELECT email_address, role FROM users WHERE id = $1", userID).Scan(&email, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNoUser
	}
	if err != nil {
		return "", "", storeError("find user", err)
	}
	if role == RoleOwner && actor != RoleOwner {
		return "", "", &Refused{Message: NotAllowed}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_links WHERE kind = 'reset' AND user_id = $1", userID); err != nil {
		return "", "", storeError("delete old reset link", err)
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO user_links (kind, token_digest, email_address, user_id, created_by, created_at, expires_at)
             VALUES ('reset', $1, $2, $3, $4, $5, $6)`,
		agents.Digest(token.value), email, userID, by.ID, now, now.Add(linkTTL))
	if err != nil {
		return "", "", storeError("create reset link", err)
	}
	err = audit.Record(ctx, tx, by.Actor(), "reset.create", audit.NewTarget("user", userID),
		map[string]any{"email": email})
	if err != nil {
		return "", "", storeError("record reset link", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", storeError("create reset link", err)
	}
	return token.value, email, nil
}

type Link struct {
	// Kind is "invite" or "reset".
	Kind         string
	EmailAddress string
}

// FindLink is the link the token is for; nil when it's unknown, past its time, or its maker may
// no longer make it.
func (a *Auth) FindLink(ctx context.Context, token string) (*Link, error) {
	var link Link
	err := a.store.Read().QueryRow(ctx,
		`SELECT kind, email_address FROM user_links
             WHERE token_digest = $1 AND expires_at > $2 AND `+MakerAllows,
		agents.Digest(token), store.Now()).Scan(&link.Kind, &link.EmailAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, storeError("find link", err)
	}
	return &link, nil
}

// AcceptLink returns the user, the link's kind ("invite" or "reset"), and the sessions a reset
// ended (none for an invite). The link is deleted with the change.
func (a *Auth) AcceptLink(ctx context.Context, token string, name string, password string) (User, string, []uuid.UUID, error) {
	if err := checkPassword(password); err != nil {
		return User{}, "", nil, err
	}
	// Looked for first: whoever has no link can't hold up the sign-ins with hashing.
	link, err := a.FindLink(ctx, token)
	if err != nil {
		return User{}, "", nil, err
	}
	if link == nil {
		return User{}, "", nil, ErrNoLink
	}
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return User{}, "", nil, passwordError(err)
	}
	now := store.Now()
	tx, err := a.store.Write(ctx)
	if err != nil {
		return User{}, "", nil, storeError("accept link", err)
	}
	defer tx.Rollback(context.Background())
	var id uuid.UUID
	var kind, email string
	var role *Role
	var userID *uuid.UUID
	err = tx.QueryRow(ctx,
		`SELECT id, kind, email_address, role, user_id FROM user_links
             WHERE token_digest = $1 AND expires_at > $2 AND `+MakerAllows,
		agents.Digest(token), now).Scan(&id, &kind, &email, &role, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, "", nil, ErrNoLink
	}
	if err != nil {
		return User{}, "", nil, storeError("find link", err)
	}
	var user User
	var ended []uuid.UUID
	switch {
	case kind == "invite" && role != nil:
		var hasUser bool
		err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE email_address = $1)", email).Scan(&hasUser)
		if err != nil {
			return User{}, "", nil, storeError("find user", err)
		}
		if hasUser {
			return User{}, "", nil, &Conflict{Message: "That email already has an account."}
		}
		user, err = scanUser(tx.QueryRow(ctx,
			`INSERT INTO users (name, email_address, password_hash, role, created_at, updated_at)
                     VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, name, email_address, role`,
			givenName(name), email, hash, *role, now, now))
		if err != nil {
			return User{}, "", nil, storeError("create user", err)
		}
	case kind == "reset" && userID != nil:
		user, err = scanUser(tx.QueryRow(ctx,
			`UPDATE users SET password_hash = $1, updated_at = $2 WHERE id = $3
                     RETURNING id, name, email_address, role`,
			hash, now, *userID))
		if err != nil {
			return User{}, "", nil, storeError("reset password", err)
		}
		ended, err = scanIDs(tx.Query(ctx, "DELETE FROM sessions WHERE user_id = $1 RETURNING id", *userID))
		if err != nil {
			return User{}, "", nil, storeError("end sessions", err)
		}
		if err := dropResetLinks(ctx, tx, *userID); err != nil {
			return User{}, "", nil, err
		}
	default:
		return User{}, "", nil, ErrNoLink
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_links WHERE id = $1", id); err != nil {
		return User{}, "", nil, storeError("delete link", err)
	}
	if err := recordAccept(ctx, tx, user, kind, email); err != nil {
		return User{}, "", nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, "", nil, storeError("accept link", err)
	}
	return user, kind, ended, nil
}

// SetRole returns the role the user had before.
func (a *Auth) SetRole(ctx context.Context, by User, userID uuid.UUID, role Role) (Role, error) {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return 0, storeError("set role", err)
	}
	defer tx.Rollback(context.Background())
	actor, err := adminRole(ctx, tx, by.ID)
	if err != nil {
		return 0, err
	}
	if by.ID == userID {
		return 0, &Refused{Message: "You can't change your own role."}
	}
	current, err := userRole(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	if actor != RoleOwner && (current == RoleOwner || role == RoleOwner) {
		return 0, &Refused{Message: NotAllowed}
	}
	if current == RoleOwner && role != RoleOwner {
		owners, err := ownerCount(ctx, tx)
		if err != nil {
			return 0, err
		}
		if owners <= 1 {
			return 0, &Conflict{Message: "There must be at least one Owner."}
		}
	}
	_, err = tx.Exec(ctx, "UPDATE users SET role = $1, updated_at = $2 WHERE id = $3", role, store.Now(), userID)
	if err != nil {
		return 0, storeError("set role", err)
	}
	err = audit.Record(ctx, tx, by.Actor(), "user.role", audit.NewTarget("user", userID),
		map[string]any{"from": current, "to": role})
	if err != nil {
		return 0, storeError("record role", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, storeError("set role", err)
	}
	return current, nil
}

// RemoveUser returns the ended sessions' ids, for the caller to hang up their live streams.
func (a *Auth) RemoveUser(ctx context.Context, by User, userID uuid.UUID) ([]uuid.UUID, error) {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return nil, storeError("remove user", err)
	}
	defer tx.Rollback(context.Background())
	actor, err := adminRole(ctx, tx, by.ID)
	if err != nil {
		return nil, err
	}
	if by.ID == userID {
		return nil, &Refused{Message: "You can't remove yourself."}
	}
	current, err := userRole(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if actor != RoleOwner && current == RoleOwner {
		return nil, &Refused{Message: NotAllowed}
	}
	if current == RoleOwner {
		owners, err := ownerCount(ctx, tx)
		if err != nil {
			return nil, err
		}
		if owners <= 1 {
			return nil, &Conflict{Message: "There must be at least one Owner."}
		}
	}
	ended, err := scanIDs(tx.Query(ctx, "DELETE FROM sessions WHERE user_id = $1 RETURNING id", userID))
	if err != nil {
		return nil, storeError("end sessions", err)
	}
	var email string
	err = tx.QueryRow(ctx, "DELETE FROM users WHERE id = $1 RETURNING email_address", userID).Scan(&email)
	if err != nil {
		return nil, storeError("remove user", err)
	}
	err = audit.Record(ctx, tx, by.Actor(), "user.remove", audit.NewTarget("user", userID),
		map[string]any{"email": email})
	if err != nil {
		return nil, storeError("record remove", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, storeError("remove user", err)
	}
	return ended, nil
}

func (a *Auth) DeleteExpiredLinks(ctx context.Context) (int64, error) {
	tx, err := a.store.Write(ctx)
	if err != nil {
		return 0, storeError("delete expired links", err)
	}
	defer tx.Rollback(context.Background())
	done, err := tx.Exec(ctx, "DELETE FROM user_links WHERE expires_at <= $1", store.Now())
	if err != nil {
		return 0, storeError("delete expired links", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, storeError("delete expired links", err)
	}
	return done.RowsAffected(), nil
}
