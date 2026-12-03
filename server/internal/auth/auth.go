package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// IdleTimeout ends a session nobody has used for this long.
	IdleTimeout = 14 * 24 * time.Hour
	// MaxAge ends a session this long after it started, however used.
	MaxAge = 90 * 24 * time.Hour
	// TouchEvery is the least time between updates to a session's updated_at.
	TouchEvery = time.Hour
	// MinPassword is the shortest password, in characters.
	MinPassword = 12
	// MaxPassword is the longest password, in bytes: bcrypt's limit.
	MaxPassword = 72

	// bcryptCost is the work factor of password digests.
	bcryptCost = 12
)

var (
	// ErrInvalidCredentials is returned for any failed sign-in, whatever the cause.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrFirstRunClosed is returned once a user exists.
	ErrFirstRunClosed = errors.New("auth: first run is closed")
	// ErrNoSession is returned for a session that is missing or has expired.
	ErrNoSession = errors.New("auth: no active session")
)

// dummyDigest is compared against when an email address is unknown, so a miss
// costs as much as a wrong password.
const dummyDigest = "$2a$12$XkbaMyrNRg0cp6ZpCvFe7.TRvFP4CdiKz2K7qdJ5E0wEO1ZmMaD6G"

// emailPattern is the HTML standard's valid email address, the check an
// <input type=email> makes in the browser.
var emailPattern = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")

// User is a person who can sign in.
type User struct {
	ID           int64
	Name         string
	EmailAddress string
}

// DisplayName is the name, or the email address when the name is blank.
func (u User) DisplayName() string {
	if strings.TrimSpace(u.Name) != "" {
		return u.Name
	}
	return u.EmailAddress
}

// Session is one sign-in.
type Session struct {
	ID, UserID           int64
	CreatedAt, UpdatedAt time.Time
}

// ExpiresAt is when the session lapses if it is not used again.
func (s Session) ExpiresAt() time.Time {
	idle, max := s.UpdatedAt.Add(IdleTimeout), s.CreatedAt.Add(MaxAge)
	if max.Before(idle) {
		return max
	}
	return idle
}

// FirstUser is the form that creates the first user.
type FirstUser struct{ SetupCode, Name, EmailAddress, Password string }

// ValidationError lists what is wrong with a form, by field name. Messages
// are shown as "<Label> <message>".
type ValidationError struct{ Fields map[string][]string }

func (e ValidationError) Error() string {
	parts := make([]string, 0, len(e.Fields))
	for field, msgs := range e.Fields {
		for _, m := range msgs {
			parts = append(parts, field+" "+m)
		}
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

func (e ValidationError) add(field, msg string) {
	e.Fields[field] = append(e.Fields[field], msg)
}

// Service holds the sign-in rules over a store.
type Service struct {
	store  *store.Store
	secret string
	now    func() time.Time

	// firstRun serializes first-run creation, so racing requests cost one
	// bcrypt hash, not one each.
	firstRun sync.Mutex
}

// NewService returns a Service. now is the clock; secret is MERIDIAN_SECRET_KEY.
func NewService(s *store.Store, secret string, now func() time.Time) *Service {
	return &Service{store: s, secret: secret, now: now}
}

// stamp is the current time as the store writes it: UTC, whole microseconds.
func (a *Service) stamp() store.Time {
	return store.Time{Time: a.now().UTC().Truncate(time.Microsecond)}
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func fromRow(u db.User) User {
	return User{ID: u.ID, Name: u.Name.String, EmailAddress: u.EmailAddress}
}

// HasUser reports whether first run is over.
func (a *Service) HasUser(ctx context.Context) (bool, error) {
	n, err := db.New(a.store.ReadDB()).CountUsers(ctx)
	if err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return n > 0, nil
}

// Authenticate returns the user with this email address and password, or
// ErrInvalidCredentials.
func (a *Service) Authenticate(ctx context.Context, email, password string) (User, error) {
	email = normalizeEmail(email)
	if email == "" || password == "" || len(password) > MaxPassword {
		return User{}, ErrInvalidCredentials
	}
	row, err := db.New(a.store.ReadDB()).GetUserByEmail(ctx, email)
	digest := row.PasswordDigest
	switch {
	case errors.Is(err, sql.ErrNoRows):
		digest = dummyDigest
	case err != nil:
		return User{}, fmt.Errorf("find user: %w", err)
	}
	cmpErr := bcrypt.CompareHashAndPassword([]byte(digest), []byte(password))
	if errors.Is(cmpErr, bcrypt.ErrMismatchedHashAndPassword) || errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrInvalidCredentials
	}
	if cmpErr != nil {
		return User{}, fmt.Errorf("check password: %w", cmpErr)
	}
	return fromRow(row), nil
}

// validateLogin adds to invalid what is wrong with an email address and a
// password, and returns the normalized email address. A blank password is an
// error unless blankPassword says it means "keep the current one".
func validateLogin(invalid ValidationError, emailAddress, password string, blankPassword bool) string {
	email := normalizeEmail(emailAddress)
	switch {
	case email == "":
		invalid.add("email_address", "can't be blank")
	case !emailPattern.MatchString(email):
		invalid.add("email_address", "is invalid")
	}
	switch {
	case password == "" && blankPassword:
	case password == "":
		invalid.add("password", "can't be blank")
	case utf8.RuneCountInString(password) < MinPassword:
		invalid.add("password", fmt.Sprintf("is too short (minimum is %d characters)", MinPassword))
	case len(password) > MaxPassword:
		invalid.add("password", fmt.Sprintf("is too long (maximum is %d characters)", MaxPassword))
	}
	return email
}

// UserUpdate is the form that changes a user. An empty Password, or one of
// only whitespace, keeps the current one.
type UserUpdate struct{ Name, EmailAddress, Password string }

// UpdateUser changes the user's name and email address, and their password
// when one is given, in one transaction. A new password also ends every
// session of the user but keepSessionID. A form with problems returns a
// ValidationError and changes nothing. The password is in no event.
func (a *Service) UpdateUser(ctx context.Context, userID, keepSessionID int64, in UserUpdate) (User, error) {
	// A password of only whitespace keeps the current one too, as a blank one does.
	if strings.TrimSpace(in.Password) == "" {
		in.Password = ""
	}
	invalid := ValidationError{Fields: map[string][]string{}}
	email := validateLogin(invalid, in.EmailAddress, in.Password, true)
	if len(invalid.Fields) > 0 {
		return User{}, invalid
	}
	var digest []byte
	if in.Password != "" {
		var err error
		if digest, err = bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost); err != nil {
			return User{}, fmt.Errorf("hash password: %w", err)
		}
	}

	var user User
	now := a.stamp()
	err := a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		other, err := q.GetUserByEmail(ctx, email)
		switch {
		case err == nil && other.ID != userID:
			invalid.add("email_address", "has already been taken")
			return invalid
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("find user by email: %w", err)
		}
		row, err := q.UpdateUser(ctx, db.UpdateUserParams{
			Name:         sql.NullString{String: strings.TrimSpace(in.Name), Valid: true},
			EmailAddress: email,
			UpdatedAt:    now,
			ID:           userID,
		})
		if err != nil {
			return fmt.Errorf("update user: %w", err)
		}
		if digest != nil {
			if err := q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{PasswordDigest: string(digest), UpdatedAt: now, ID: userID}); err != nil {
				return fmt.Errorf("update password: %w", err)
			}
			if err := q.DeleteOtherSessions(ctx, db.DeleteOtherSessionsParams{UserID: userID, ID: keepSessionID}); err != nil {
				return fmt.Errorf("end other sessions: %w", err)
			}
		}
		user = fromRow(row)
		return events.Record(ctx, q, events.Event{
			Action:  "user.updated",
			ActorID: userID,
			Subject: &events.Subject{Type: "User", ID: userID},
			Details: store.Details{"summary": "Updated your account"},
			At:      now.Time,
		})
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// CreateFirstUser creates the one user, if there is none and the setup code
// is right. A form with problems returns a ValidationError.
func (a *Service) CreateFirstUser(ctx context.Context, in FirstUser) (User, error) {
	if has, err := a.HasUser(ctx); err != nil {
		return User{}, err
	} else if has {
		return User{}, ErrFirstRunClosed
	}

	invalid := ValidationError{Fields: map[string][]string{}}
	code := strings.ToLower(strings.TrimSpace(in.SetupCode))
	if subtle.ConstantTimeCompare([]byte(code), []byte(SetupCode(a.secret))) != 1 {
		invalid.add("setup_code", "doesn't match the one in Meridian's log")
		return User{}, invalid
	}

	email := validateLogin(invalid, in.EmailAddress, in.Password, false)
	if len(invalid.Fields) > 0 {
		return User{}, invalid
	}

	a.firstRun.Lock()
	defer a.firstRun.Unlock()
	if has, err := a.HasUser(ctx); err != nil {
		return User{}, err
	} else if has {
		return User{}, ErrFirstRunClosed
	}

	digest, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}

	var user User
	now := a.stamp()
	err = a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		n, err := q.CountUsers(ctx)
		if err != nil {
			return fmt.Errorf("count users: %w", err)
		}
		if n > 0 {
			return ErrFirstRunClosed
		}
		row, err := q.CreateUser(ctx, db.CreateUserParams{
			Name:           sql.NullString{String: strings.TrimSpace(in.Name), Valid: true},
			EmailAddress:   email,
			PasswordDigest: string(digest),
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		user = fromRow(row)
		return nil
	})
	return user, err
}

func sessionFromRow(s db.Session) Session {
	return Session{ID: s.ID, UserID: s.UserID, CreatedAt: s.CreatedAt.Time, UpdatedAt: s.UpdatedAt.Time}
}

// maxUserAgent is the most of a User-Agent a session keeps, in bytes.
const maxUserAgent = 512

// Client is where a sign-in came from: the browser's User-Agent and the
// client's address. Either may be empty.
type Client struct{ UserAgent, IP string }

// StartSession records a sign-in for the user, from client.
func (a *Service) StartSession(ctx context.Context, userID int64, client Client) (Session, error) {
	now := a.stamp()
	var sess Session
	err := a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		row, err := db.New(tx).CreateSession(ctx, db.CreateSessionParams{
			UserID:    userID,
			CreatedAt: now,
			UpdatedAt: now,
			UserAgent: nullText(cutUTF8(strings.TrimSpace(client.UserAgent), maxUserAgent)),
			Ip:        nullText(strings.TrimSpace(client.IP)),
		})
		if err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		sess = sessionFromRow(row)
		return nil
	})
	return sess, err
}

// ResumeSession returns the session and its user if the session is still
// active, moving its updated_at on if it has not moved for TouchEvery.
// Otherwise it returns ErrNoSession.
func (a *Service) ResumeSession(ctx context.Context, id int64) (Session, User, error) {
	q := db.New(a.store.ReadDB())
	row, err := q.GetSession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, User{}, ErrNoSession
	}
	if err != nil {
		return Session{}, User{}, fmt.Errorf("find session: %w", err)
	}
	sess := sessionFromRow(row)
	now := a.stamp()
	if now.After(sess.ExpiresAt()) {
		return Session{}, User{}, ErrNoSession
	}
	userRow, err := q.GetUser(ctx, sess.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, User{}, ErrNoSession
	}
	if err != nil {
		return Session{}, User{}, fmt.Errorf("find session user: %w", err)
	}
	if now.Sub(sess.UpdatedAt) > TouchEvery {
		err := a.store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).TouchSession(ctx, db.TouchSessionParams{UpdatedAt: now, ID: id})
		})
		if err != nil {
			return Session{}, User{}, fmt.Errorf("touch session: %w", err)
		}
		sess.UpdatedAt = now.Time
	}
	return sess, fromRow(userRow), nil
}

// EndSession deletes the session. A session that is already gone is not an error.
func (a *Service) EndSession(ctx context.Context, id int64) error {
	return a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		if err := db.New(tx).DeleteSession(ctx, id); err != nil {
			return fmt.Errorf("delete session: %w", err)
		}
		return nil
	})
}

// DeleteExpiredSessions deletes the sessions that ResumeSession would refuse:
// unused for IdleTimeout, or started more than MaxAge ago. It returns how many.
func (a *Service) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	now := a.now().UTC()
	var n int64
	err := a.store.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		n, err = db.New(tx).DeleteExpiredSessions(ctx, db.DeleteExpiredSessionsParams{
			IdleBefore:    store.Time{Time: now.Add(-IdleTimeout)},
			StartedBefore: store.Time{Time: now.Add(-MaxAge)},
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

// cutUTF8 is s cut to at most n bytes, not splitting a character.
func cutUTF8(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// nullText is s, or NULL when it is empty.
func nullText(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}
