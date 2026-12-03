package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// InviteTTL is how long an invite link works.
const InviteTTL = 7 * 24 * time.Hour

var (
	// ErrInviteGone is returned for an invite that is unknown, used, deleted
	// or expired: the link no longer works, whatever the reason.
	ErrInviteGone = errors.New("auth: the invite no longer works")
	// ErrRemoveSelf is returned when someone tries to remove themselves.
	ErrRemoveSelf = errors.New("auth: you can't remove yourself")
	// ErrNoUser is returned for a user that doesn't exist.
	ErrNoUser = errors.New("auth: no such user")
)

func inviteDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateInvite makes an invite for email from the user by. It returns the
// token, which is shown once: only its digest is stored.
func (a *Service) CreateInvite(ctx context.Context, by int64, email string) (db.Invite, string, error) {
	invalid := ValidationError{Fields: map[string][]string{}}
	email = normalizeEmail(email)
	switch {
	case email == "":
		invalid.add("email", "can't be blank")
	case !emailPattern.MatchString(email):
		invalid.add("email", "is invalid")
	}
	if len(invalid.Fields) > 0 {
		return db.Invite{}, "", invalid
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return db.Invite{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := a.stamp()
	var row db.Invite
	err := a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if _, err := q.GetUserByEmail(ctx, email); err == nil {
			invalid.add("email", "is already a user")
			return invalid
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var err error
		row, err = q.CreateInvite(ctx, db.CreateInviteParams{
			Digest: inviteDigest(token), Email: email, InvitedBy: sql.NullInt64{Int64: by, Valid: true},
			ExpiresAt: store.Time{Time: now.Time.Add(InviteTTL)}, CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create invite: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action: "user.invited", ActorID: by, Subject: &events.Subject{Type: "Invite", ID: row.ID},
			Details: store.Details{"summary": "Invited " + email}, At: now.Time,
		})
	})
	return row, token, err
}

// Invitation is the form that accepts an invite.
type Invitation struct{ Token, Name, Password string }

// AcceptInvite makes a user from an open invite, with the invite's email
// address, and marks the invite used. A used, expired or unknown token is
// ErrInviteGone; a form with problems is a ValidationError.
func (a *Service) AcceptInvite(ctx context.Context, in Invitation) (User, error) {
	invalid := ValidationError{Fields: map[string][]string{}}
	if strings.TrimSpace(in.Name) == "" {
		invalid.add("name", "can't be blank")
	}
	invite, err := db.New(a.store.ReadDB()).GetInviteByDigest(ctx, inviteDigest(in.Token))
	now := a.stamp()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, ErrInviteGone
	case err != nil:
		return User{}, err
	case invite.AcceptedAt.Valid || !now.Time.Before(invite.ExpiresAt.Time):
		return User{}, ErrInviteGone
	}
	validateLogin(invalid, invite.Email, in.Password, false)
	if len(invalid.Fields) > 0 {
		return User{}, invalid
	}
	digest, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}
	var user User
	err = a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		// Marking it used first, in the transaction, is what lets only one
		// of two racing accepts through.
		if n, err := q.AcceptInvite(ctx, db.AcceptInviteParams{AcceptedAt: store.NullTime{Time: now, Valid: true}, ID: invite.ID}); err != nil {
			return err
		} else if n == 0 {
			return ErrInviteGone
		}
		if _, err := q.GetUserByEmail(ctx, invite.Email); err == nil {
			return ErrInviteGone
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		row, err := q.CreateUser(ctx, db.CreateUserParams{
			Name:         sql.NullString{String: strings.TrimSpace(in.Name), Valid: true},
			EmailAddress: invite.Email, PasswordDigest: string(digest), CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		user = fromRow(row)
		return events.Record(ctx, q, events.Event{
			Action: "user.joined", ActorID: row.ID, Subject: &events.Subject{Type: "User", ID: row.ID},
			Details: store.Details{"summary": user.DisplayName() + " joined"}, At: now.Time,
		})
	})
	return user, err
}

// RemoveUser deletes the user id and, with them, their sessions. Nobody
// removes themselves: that would leave a Meridian nobody can sign in to.
func (a *Service) RemoveUser(ctx context.Context, actor, id int64) error {
	if actor == id {
		return ErrRemoveSelf
	}
	now := a.stamp()
	return a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		row, err := q.GetUser(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoUser
		} else if err != nil {
			return err
		}
		if _, err := q.DeleteUser(ctx, id); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{
			Action: "user.removed", ActorID: actor, Subject: &events.Subject{Type: "User", ID: id},
			Details: store.Details{"summary": "Removed " + fromRow(row).DisplayName()}, At: now.Time,
		})
	})
}
