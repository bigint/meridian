package auth

import (
	"errors"
	"fmt"

	"github.com/bigint/meridian/server/store"
)

// What can go wrong in auth. An invalid form comes back as a form.FieldErrors; a refusal or a
// conflict as a *Refused or *Conflict, whose message is for people; a store failure is
// wrapped as "auth: <what>: <err>"; a password failure as "auth: <err>" (check ErrPasswordBusy with
// errors.Is).
var (
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrFirstRunClosed     = errors.New("auth: first run is closed")
	ErrNoUser             = errors.New("auth: there is no user with that email address")
	ErrNoLink             = errors.New("auth: no such link")
	ErrNoInvite           = errors.New("auth: no such invite")
)

// NotAllowed is what a person reads when their role can't make a change.
const NotAllowed = "Your role can't do this."

// Refused is a change the actor may not make.
type Refused struct {
	Message string
}

func (e *Refused) Error() string {
	return "auth: refused: " + e.Message
}

// Conflict is a change the data as it is doesn't allow.
type Conflict struct {
	Message string
}

func (e *Conflict) Error() string {
	return "auth: conflict: " + e.Message
}

func storeError(what string, err error) error {
	return fmt.Errorf("auth: %s: %w", what, err)
}

func passwordError(err error) error {
	return fmt.Errorf("auth: %w", err)
}

// Auth signs people in and keeps their accounts.
type Auth struct {
	store     *store.Store
	setupCode string
	https     bool
	grants    Grants
}

func New(s *store.Store, secretKey string, https bool) *Auth {
	return &Auth{
		store:     s,
		setupCode: SetupCode(secretKey),
		https:     https,
		grants:    newGrants(secretKey),
	}
}

// SetupCode is the code that opens first run on this install.
func (a *Auth) SetupCode() string {
	return a.setupCode
}

// Grants signs and checks the grants live streams are opened with.
func (a *Auth) Grants() Grants {
	return a.grants
}
