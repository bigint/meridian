package notify

// Where Meridian sends notifications. Each kind of channel has a file here with its own settings,
// check and send, kept as one row of notification_channels: its plain settings as JSON, its one
// secret sealed for the kind.
//
// A new kind adds a Kind, its name in the table's CHECK, its file here, its routes in
// api/notifications.go and its form on the web's Notifications page.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Notifier is what the account emails and Owners' alerts read and send with.
type Notifier struct {
	Config *config.Config
	Store  *store.Store
	Vault  *vault.Vault
	Git    *githost.GitHub
}

// Kind is a kind of channel (TypeScript: NotificationKind).
type Kind string

const KindEmail Kind = "email"

func (k Kind) String() string {
	return string(k)
}

func (k *Kind) UnmarshalText(text []byte) error {
	switch Kind(text) {
	case KindEmail:
		*k = Kind(text)
		return nil
	}
	return fmt.Errorf("unknown notification kind %q", text)
}

func (k Kind) binding() vault.Binding {
	return vault.BindingNotification(string(k))
}

// Refused is written for people: what the channel's server or the address got wrong. Other
// notification errors are a store failure ("read or write a notification channel: …") or a vault
// one ("a notification channel's secret: …").
type Refused struct {
	Message string
}

func (e *Refused) Error() string {
	return e.Message
}

func storeError(err error) error {
	return fmt.Errorf("read or write a notification channel: %w", err)
}

func vaultError(err error) error {
	return fmt.Errorf("a notification channel's secret: %w", err)
}

// Channel is a channel that is set: its settings, and its secret still sealed (nil when none).
type Channel[S any] struct {
	Kind     Kind
	Settings S
	Sealed   []byte
}

func (c *Channel[S]) HasSecret() bool {
	return c.Sealed != nil
}

// Secret is the channel's secret, opened; nil when it has none.
func (c *Channel[S]) Secret(v *vault.Vault) (*string, error) {
	if c.Sealed == nil {
		return nil, nil
	}
	secret, err := v.OpenString(c.Kind.binding(), c.Sealed)
	if err != nil {
		return nil, vaultError(err)
	}
	return &secret, nil
}

// load is the channel of the kind; nil when it isn't set.
func load[S any](ctx context.Context, db store.DB, kind Kind) (*Channel[S], error) {
	var settings S
	var sealed []byte
	err := db.QueryRow(ctx,
		"SELECT settings, secret FROM notification_channels WHERE kind = $1", kind).Scan(&settings, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, storeError(err)
	}
	return &Channel[S]{Kind: kind, Settings: settings, Sealed: sealed}, nil
}

// Save sets a channel, or changes it; no secret clears the one it had.
func Save(ctx context.Context, db store.DB, v *vault.Vault, kind Kind, settings any, secret *string, now time.Time) error {
	var sealed []byte
	if secret != nil {
		made, err := v.SealString(kind.binding(), *secret)
		if err != nil {
			return vaultError(err)
		}
		sealed = made
	}
	_, err := db.Exec(ctx,
		`INSERT INTO notification_channels (kind, settings, secret, updated_at)
         VALUES ($1, $2, $3, $4)
         ON CONFLICT (kind) DO UPDATE SET settings = excluded.settings,
           secret = excluded.secret, updated_at = excluded.updated_at`,
		kind, settings, sealed, now)
	if err != nil {
		return storeError(err)
	}
	return nil
}

func Remove(ctx context.Context, db store.DB, kind Kind) error {
	if _, err := db.Exec(ctx, "DELETE FROM notification_channels WHERE kind = $1", kind); err != nil {
		return storeError(err)
	}
	return nil
}

func refusal(err error) error {
	return &Refused{Message: err.Error()}
}
