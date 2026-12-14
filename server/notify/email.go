package notify

// Email, through an SMTP server. Port 465 is TLS from the start; any other port must offer
// STARTTLS. No username means no sign-in; the secret is the password.

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	gomail "github.com/wneessen/go-mail"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

const tlsPort = 465

// How long a connection and each step of it may take.
const timeout = 60 * time.Second

type Settings struct {
	Host        string  `json:"host"`
	Port        uint16  `json:"port"`
	Username    *string `json:"username"`
	FromAddress string  `json:"from_address"`
}

// LoadEmail is the email channel; nil when email isn't set.
func LoadEmail(ctx context.Context, db store.DB) (*Channel, error) {
	var c Channel
	err := db.QueryRow(ctx,
		"SELECT settings, secret FROM notification_channels WHERE kind = $1", KindEmail).Scan(&c.Settings, &c.Sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, storeError(err)
	}
	return &c, nil
}

// Mailbox reads `"Name <address>"` or a bare address.
func Mailbox(address string) (*mail.Address, bool) {
	parsed, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil {
		return nil, false
	}
	return parsed, true
}

func transport(settings Settings, password *string) (*gomail.Client, error) {
	options := []gomail.Option{
		gomail.WithPort(int(settings.Port)),
		gomail.WithTimeout(timeout),
	}
	if settings.Port == tlsPort {
		options = append(options, gomail.WithSSL())
	} else {
		options = append(options, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	if settings.Username != nil {
		secret := ""
		if password != nil {
			secret = *password
		}
		options = append(options,
			gomail.WithOpportunisticSMTPAuth(gomail.SMTPAuthPlain, gomail.SMTPAuthLogin),
			gomail.WithUsername(*settings.Username),
			gomail.WithPassword(secret),
		)
	}
	client, err := gomail.NewClient(settings.Host, options...)
	if err != nil {
		return nil, refusal(err)
	}
	return client, nil
}

// CheckEmail connects, and signs in if there's a username, without sending anything.
func CheckEmail(ctx context.Context, settings Settings, password *string) error {
	client, err := transport(settings, password)
	if err != nil {
		return err
	}
	conn, err := client.DialToSMTPClientWithContext(ctx)
	if err != nil {
		return refusal(err)
	}
	connected := conn.Noop() == nil
	_ = client.CloseWithSMTPClient(conn)
	if !connected {
		return &Refused{Message: fmt.Sprintf("%s:%d didn't answer", settings.Host, settings.Port)}
	}
	return nil
}

// SendEmail sends a plain-text email to one person; false when email isn't set.
func SendEmail(ctx context.Context, s *store.Store, v *vault.Vault, to string, subject string, body string) (bool, error) {
	channel, err := LoadEmail(ctx, s.Read())
	if err != nil {
		return false, err
	}
	if channel == nil {
		return false, nil
	}
	password, err := channel.Secret(v)
	if err != nil {
		return false, err
	}
	if err := Deliver(ctx, channel.Settings, password, to, subject, body); err != nil {
		return false, err
	}
	return true, nil
}

// Deliver sends a plain-text email to one person, through these settings.
func Deliver(ctx context.Context, settings Settings, password *string, to string, subject string, body string) error {
	from, ok := Mailbox(settings.FromAddress)
	if !ok {
		return &Refused{Message: "the from address isn't an email address"}
	}
	recipient, ok := Mailbox(to)
	if !ok {
		return &Refused{Message: fmt.Sprintf("%s isn't an email address", to)}
	}
	message := gomail.NewMsg(gomail.WithNoDefaultUserAgent())
	message.FromMailAddress(from)
	message.ToMailAddress(recipient)
	message.Subject(subject)
	message.SetBodyString(gomail.TypeTextPlain, body)
	client, err := transport(settings, password)
	if err != nil {
		return err
	}
	if err := client.DialAndSendWithContext(ctx, message); err != nil {
		return refusal(err)
	}
	return nil
}
