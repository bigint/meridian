package notify

// Where Meridian sends notifications. A channel is kept as one row of notification_channels: its
// plain settings as JSON, its one secret sealed for the kind.

import (
	"context"
	"fmt"
	"time"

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

// Channel is the email channel when it is set: its settings, and its secret still sealed (nil
// when none).
type Channel struct {
	Settings Settings
	Sealed   []byte
}

func (c *Channel) HasSecret() bool {
	return c.Sealed != nil
}

// Secret is the channel's secret, opened; nil when it has none.
func (c *Channel) Secret(v *vault.Vault) (*string, error) {
	if c.Sealed == nil {
		return nil, nil
	}
	secret, err := v.OpenString(KindEmail.binding(), c.Sealed)
	if err != nil {
		return nil, vaultError(err)
	}
	return &secret, nil
}

// Save sets a channel, or changes it; no secret clears the one it had.
func Save(ctx context.Context, db store.DB, v *vault.Vault, kind Kind, settings Settings, secret *string, now time.Time) error {
	var sealed []byte
	if secret != nil {
		sealed = v.SealString(kind.binding(), *secret)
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
