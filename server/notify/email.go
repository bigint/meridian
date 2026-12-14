package notify

// Email, through an SMTP server. Port 465 is TLS from the start; any other port must offer
// STARTTLS. No username means no sign-in; the secret is the password.

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	gomail "github.com/wneessen/go-mail"
	"github.com/wneessen/go-mail/smtp"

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
func LoadEmail(ctx context.Context, db store.DB) (*Channel[Settings], error) {
	return load[Settings](ctx, db, KindEmail)
}

// Mailbox reads `"Name <address>"` or a bare address.
func Mailbox(address string) (*mail.Address, bool) {
	parsed, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil {
		return nil, false
	}
	return parsed, true
}

// smtpAuth signs in with PLAIN when the server offers it, else LOGIN.
type smtpAuth struct {
	username string
	password string
	host     string
	chosen   smtp.Auth
}

func (a *smtpAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	switch {
	case slices.Contains(server.Auth, "PLAIN"):
		a.chosen = smtp.PlainAuth("", a.username, a.password, a.host, false)
	case slices.Contains(server.Auth, "LOGIN"):
		a.chosen = smtp.LoginAuth(a.username, a.password, a.host, false)
	default:
		return "", nil, errors.New("the server offers neither PLAIN nor LOGIN sign-in")
	}
	return a.chosen.Start(server)
}

func (a *smtpAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	return a.chosen.Next(fromServer, more)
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
		auth := &smtpAuth{username: *settings.Username, password: secret, host: settings.Host}
		options = append(options, gomail.WithSMTPAuthCustom(auth))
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
	encoding := gomail.EncodingQP
	if sevenBit(body) {
		encoding = gomail.EncodingUSASCII
	}
	message := gomail.NewMsg(
		gomail.WithNoDefaultUserAgent(),
		gomail.WithCharset(gomail.CharsetUTF8),
		gomail.WithEncoding(encoding),
	)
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

// sevenBit: plain ASCII with short lines goes as it is; anything else is quoted-printable.
func sevenBit(body string) bool {
	if !utf8.ValidString(body) {
		return false
	}
	for line := range strings.SplitSeq(body, "\n") {
		if len(line) > 998 {
			return false
		}
	}
	for i := 0; i < len(body); i++ {
		if body[i] >= utf8.RuneSelf || (body[i] < ' ' && body[i] != '\n' && body[i] != '\r' && body[i] != '\t') {
			return false
		}
	}
	return true
}
