package api

import (
	"context"
	"errors"
	"testing"

	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/store"
)

// The saved password goes only where it was saved for.
func TestSavedPasswordStaysWithItsServer(t *testing.T) {
	a := newTestAPI(t)
	ctx := context.Background()
	username, secret := "meridian", "the saved one"
	tx, err := a.Store.Write(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	saved := notify.Settings{Host: "smtp.example.com", Port: 587, Username: &username, FromAddress: "m@example.com"}
	if err := notify.Save(ctx, tx, a.Vault, notify.KindEmail, saved, &secret, store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	same := model.EmailChannelInput{Host: "SMTP.example.com", Port: 587, Username: username, FromAddress: "new@example.com"}
	if _, password, err := a.emailSettings(ctx, same); err != nil || password == nil || *password != secret {
		t.Fatalf("another From needs the password again: %v", err)
	}
	for name, change := range map[string]func(*model.EmailChannelInput){
		"host":     func(i *model.EmailChannelInput) { i.Host = "smtp.evil.example" },
		"port":     func(i *model.EmailChannelInput) { i.Port = 2525 },
		"username": func(i *model.EmailChannelInput) { i.Username = "someone" },
	} {
		input := same
		change(&input)
		_, password, err := a.emailSettings(ctx, input)
		var refused form.FieldErrors
		if password != nil || !errors.As(err, &refused) || len(refused["password"]) == 0 {
			t.Errorf("another %s got the saved password (%v)", name, err)
		}
	}
}
