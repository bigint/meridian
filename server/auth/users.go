package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/store"
)

type User struct {
	ID           uuid.UUID
	Name         *string
	EmailAddress string
	Role         Role
}

func (u User) DisplayName() string {
	return DisplayName(u.Name, u.EmailAddress)
}

func DisplayName(name *string, email string) string {
	if name != nil {
		return *name
	}
	return email
}

func givenName(name string) *string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	return &name
}

// The columns every query that returns a user reads, in this order.
func scanUser(row pgx.Row) (User, error) {
	var user User
	err := row.Scan(&user.ID, &user.Name, &user.EmailAddress, &user.Role)
	return user, err
}

// ResetPassword ends the user's sessions too: running servers see them gone at their next
// request; open streams stay up until they reconnect.
func ResetPassword(ctx context.Context, s *store.Store, email string, password string) (User, error) {
	if err := checkPassword(password); err != nil {
		return User{}, err
	}
	hash, err := hashPassword(ctx, password)
	if err != nil {
		return User{}, passwordError(err)
	}
	now := store.Now()
	tx, err := s.Write(ctx)
	if err != nil {
		return User{}, storeError("reset password", err)
	}
	defer tx.Rollback(context.Background())
	user, err := scanUser(tx.QueryRow(ctx,
		`UPDATE users SET password_hash = $1, updated_at = $2
         WHERE email_address = $3
         RETURNING id, name, email_address, role`,
		hash, now, normalizeEmail(email)))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoUser
	}
	if err != nil {
		return User{}, storeError("reset password", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1", user.ID); err != nil {
		return User{}, storeError("end sessions", err)
	}
	if err := dropResetLinks(ctx, tx, user.ID); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, storeError("reset password", err)
	}
	return user, nil
}

// checkPassword is for a password someone sets from a link or a reset.
func checkPassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return form.Invalid("password", "can't be blank")
	}
	if problem := lengthProblem(password); problem != "" {
		return form.Invalid("password", problem)
	}
	return nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isASCIIAlphanumeric(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// validEmail checks as the HTML standard's `<input type=email>` does.
func validEmail(email string) bool {
	const localExtra = ".!#$%&'*+/=?^_`{|}~-"
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return false
	}
	if local == "" {
		return false
	}
	for _, c := range local {
		if c < utf8.RuneSelf && isASCIIAlphanumeric(byte(c)) {
			continue
		}
		if !strings.ContainsRune(localExtra, c) {
			return false
		}
	}
	for label := range strings.SplitSeq(domain, ".") {
		if len(label) < 1 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			if !isASCIIAlphanumeric(label[i]) && label[i] != '-' {
				return false
			}
		}
		if !isASCIIAlphanumeric(label[0]) || !isASCIIAlphanumeric(label[len(label)-1]) {
			return false
		}
	}
	return true
}

// checkLogin adds what is wrong with the email address and password to invalid, and returns
// the email address as it is kept.
func checkLogin(invalid *form.FieldErrors, emailAddress string, password string, blankKeeps bool) string {
	email := normalizeEmail(emailAddress)
	if email == "" {
		invalid.Add("email_address", "can't be blank")
	} else if !validEmail(email) {
		invalid.Add("email_address", "is invalid")
	}
	if password == "" {
		if !blankKeeps {
			invalid.Add("password", "can't be blank")
		}
	} else if problem := lengthProblem(password); problem != "" {
		invalid.Add("password", problem)
	}
	return email
}

func (a *Auth) HasUser(ctx context.Context) (bool, error) {
	var exists bool
	err := a.store.Read().QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&exists)
	if err != nil {
		return false, storeError("count users", err)
	}
	return exists, nil
}

// FindByEmail is the user with the email address; nil when there is none.
func (a *Auth) FindByEmail(ctx context.Context, email string) (*User, error) {
	user, err := scanUser(a.store.Read().QueryRow(ctx,
		"SELECT id, name, email_address, role FROM users WHERE email_address = $1",
		normalizeEmail(email)))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, storeError("find user", err)
	}
	return &user, nil
}

// Authenticate costs about the same time on every failure, whatever the cause.
func (a *Auth) Authenticate(ctx context.Context, email string, password string) (User, error) {
	email = normalizeEmail(email)
	if email == "" || password == "" || utf8.RuneCountInString(password) > maxLength {
		return User{}, ErrInvalidCredentials
	}
	var user User
	var passwordHash string
	err := a.store.Read().QueryRow(ctx,
		"SELECT id, name, email_address, password_hash, role FROM users WHERE email_address = $1",
		email).Scan(&user.ID, &user.Name, &user.EmailAddress, &passwordHash, &user.Role)
	found := true
	if errors.Is(err, pgx.ErrNoRows) {
		found = false
	} else if err != nil {
		return User{}, storeError("find user", err)
	}
	var hash *string
	if found {
		hash = &passwordHash
	}
	matches, err := verify(password, hash)
	if err != nil {
		return User{}, passwordError(err)
	}
	if !found || !matches {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

func (a *Auth) CreateFirstUser(ctx context.Context, request FirstRunRequest) (User, error) {
	has, err := a.HasUser(ctx)
	if err != nil {
		return User{}, err
	}
	if has {
		return User{}, ErrFirstRunClosed
	}
	code := strings.ToLower(strings.TrimSpace(request.SetupCode))
	if subtle.ConstantTimeCompare([]byte(code), []byte(a.setupCode)) != 1 {
		return User{}, form.Invalid("setup_code", "doesn't match this server's setup code")
	}
	invalid := form.FieldErrors{}
	email := checkLogin(&invalid, request.EmailAddress, request.Password, false)
	if len(invalid) > 0 {
		return User{}, invalid
	}

	hash, err := hashPassword(ctx, request.Password)
	if err != nil {
		return User{}, passwordError(err)
	}
	name := givenName(request.Name)
	at := store.Now()
	tx, err := a.store.Write(ctx)
	if err != nil {
		return User{}, storeError("create user", err)
	}
	defer tx.Rollback(context.Background())
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&exists); err != nil {
		return User{}, storeError("count users", err)
	}
	if exists {
		return User{}, ErrFirstRunClosed
	}
	user, err := scanUser(tx.QueryRow(ctx,
		`INSERT INTO users (name, email_address, password_hash, role, created_at, updated_at)
             VALUES ($1, $2, $3, 'owner', $4, $5) RETURNING id, name, email_address, role`,
		name, email, hash, at, at))
	if err != nil {
		return User{}, storeError("create user", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, storeError("create user", err)
	}
	return user, nil
}

func (a *Auth) checkCurrentPassword(ctx context.Context, userID uuid.UUID, email string, newPassword bool, current string) error {
	var emailNow, hash string
	err := a.store.Read().QueryRow(ctx,
		"SELECT email_address, password_hash FROM users WHERE id = $1", userID).Scan(&emailNow, &hash)
	if err != nil {
		return storeError("find user", err)
	}
	if !newPassword && email == emailNow {
		return nil
	}
	problem := "is wrong"
	if current == "" {
		problem = "is needed to change your email address or password"
	} else if utf8.RuneCountInString(current) <= maxLength {
		matches, err := verify(current, &hash)
		if err != nil {
			return passwordError(err)
		}
		if matches {
			return nil
		}
	}
	return form.Invalid("current_password", problem)
}

// UpdateUser needs `current_password` for a new email or password, so a stolen session can't take
// the account over. It returns the sessions it ended; the caller also hangs up their live streams.
func (a *Auth) UpdateUser(ctx context.Context, userID uuid.UUID, keepSession uuid.UUID, request UserSettingsRequest) (User, []uuid.UUID, error) {
	password := request.Password
	if strings.TrimSpace(password) == "" {
		password = ""
	}
	invalid := form.FieldErrors{}
	email := checkLogin(&invalid, request.EmailAddress, password, true)
	if len(invalid) > 0 {
		return User{}, nil, invalid
	}
	if err := a.checkCurrentPassword(ctx, userID, email, password != "", request.CurrentPassword); err != nil {
		return User{}, nil, err
	}
	var hash *string
	if password != "" {
		made, err := hashPassword(ctx, password)
		if err != nil {
			return User{}, nil, passwordError(err)
		}
		hash = &made
	}

	now := store.Now()
	name := givenName(request.Name)
	tx, err := a.store.Write(ctx)
	if err != nil {
		return User{}, nil, storeError("update user", err)
	}
	defer tx.Rollback(context.Background())
	var oldEmail string
	if err := tx.QueryRow(ctx, "SELECT email_address FROM users WHERE id = $1", userID).Scan(&oldEmail); err != nil {
		return User{}, nil, storeError("find user", err)
	}
	user, err := scanUser(tx.QueryRow(ctx,
		`UPDATE users SET name = $1, email_address = $2, updated_at = $3 WHERE id = $4
             RETURNING id, name, email_address, role`,
		name, email, now, userID))
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == "23505" {
		return User{}, nil, form.Invalid("email_address", "is taken")
	}
	if err != nil {
		return User{}, nil, storeError("update user", err)
	}
	var ended []uuid.UUID
	if hash != nil {
		_, err := tx.Exec(ctx, "UPDATE users SET password_hash = $1, updated_at = $2 WHERE id = $3",
			*hash, now, userID)
		if err != nil {
			return User{}, nil, storeError("update password", err)
		}
		ended, err = scanIDs(tx.Query(ctx,
			"DELETE FROM sessions WHERE user_id = $1 AND id <> $2 RETURNING id", userID, keepSession))
		if err != nil {
			return User{}, nil, storeError("end other sessions", err)
		}
		if err := dropResetLinks(ctx, tx, userID); err != nil {
			return User{}, nil, err
		}
	}
	err = audit.Record(ctx, tx, user.Actor(), "settings.user", audit.NewTarget("user", user.ID), map[string]any{
		"email_changed":    user.EmailAddress != oldEmail,
		"password_changed": hash != nil,
	})
	if err != nil {
		return User{}, nil, storeError("record user", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, nil, storeError("update user", err)
	}
	return user, ended, nil
}

// dropResetLinks: a link made before the password changed must not change it again.
func dropResetLinks(ctx context.Context, tx store.Tx, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "DELETE FROM user_links WHERE kind = 'reset' AND user_id = $1", userID); err != nil {
		return storeError("drop reset links", err)
	}
	return nil
}

func scanIDs(rows pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (u User) Actor() audit.Actor {
	id := u.ID
	return audit.Actor{UserID: &id, Label: u.DisplayName()}
}
