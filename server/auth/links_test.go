package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
)

const password = "correct horse battery"

func newUser(t *testing.T, st *store.Store, email string, role Role) User {
	t.Helper()
	hash := hashNow(password)
	id := storetest.One[uuid.UUID](t, st, "SELECT uuidv7()")
	storetest.Exec(t, st,
		`INSERT INTO users (id, email_address, password_hash, role, created_at, updated_at)
         VALUES ($1, $2, $3, $4, now(), now())`, id, email, hash, role)
	return User{ID: id, EmailAddress: email, Role: role}
}

func resetLink(t *testing.T, st *store.Store, user User, token string) {
	t.Helper()
	storetest.Exec(t, st,
		`INSERT INTO user_links (kind, token_digest, email_address, user_id, created_by, created_at, expires_at)
         VALUES ('reset', $1, $2, $3, $3, now(), now() + interval '1 day')`,
		agents.Digest(token), user.EmailAddress, user.ID)
}

// Someone without a link gets no password hashed, so they can't take the places sign-ins need.
func TestAcceptUnknownLinkHashesNothing(t *testing.T) {
	a := New(storetest.Open(t), "test", false)
	for range cap(running) {
		running <- struct{}{}
	}
	defer func() {
		for range cap(running) {
			<-running
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, _, err := a.AcceptLink(ctx, "no such link", "", password); !errors.Is(err, ErrNoLink) {
		t.Fatalf("answered %v", err)
	}
}

func TestNewPasswordEndsResetLinks(t *testing.T) {
	st := storetest.Open(t)
	a := New(st, "test", false)
	ctx := context.Background()
	user := newUser(t, st, "owner@example.com", RoleOwner)
	links := func() int64 {
		return storetest.One[int64](t, st, "SELECT count(*) FROM user_links")
	}
	resetLink(t, st, user, "one")
	resetLink(t, st, user, "two")
	if _, _, _, err := a.AcceptLink(ctx, "one", "", "another password"); err != nil {
		t.Fatal(err)
	}
	if n := links(); n != 0 {
		t.Errorf("%d links left after one was used", n)
	}
	resetLink(t, st, user, "three")
	if _, err := ResetPassword(ctx, st, user.EmailAddress, password); err != nil {
		t.Fatal(err)
	}
	if n := links(); n != 0 {
		t.Errorf("%d links left after a reset on the server", n)
	}
	resetLink(t, st, user, "four")
	_, _, err := a.UpdateUser(ctx, user.ID, uuid.UUID{}, UserSettingsRequest{
		EmailAddress: user.EmailAddress, CurrentPassword: password, Password: "yet another password",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := links(); n != 0 {
		t.Errorf("%d links left after a change in Settings", n)
	}
}

func TestEmailOfAnotherUserIsRefused(t *testing.T) {
	st := storetest.Open(t)
	user := newUser(t, st, "owner@example.com", RoleOwner)
	newUser(t, st, "taken@example.com", RoleMember)
	_, _, err := New(st, "test", false).UpdateUser(context.Background(), user.ID, uuid.UUID{}, UserSettingsRequest{
		EmailAddress: "taken@example.com", CurrentPassword: password,
	})
	var refused form.FieldErrors
	if !errors.As(err, &refused) || len(refused["email_address"]) == 0 {
		t.Fatalf("answered %v", err)
	}
}
