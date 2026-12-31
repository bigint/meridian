package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

// sessionRoutes are public: the gate lets them through without a session, so each looks for one
// itself.
func (s *AppState) sessionRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/session", Handler: s.handleSessionGet},
		{Pattern: "POST /api/session", Handler: s.handleSessionSignIn},
		{Pattern: "DELETE /api/session", Handler: s.handleSessionSignOut},
		{Pattern: "GET /api/setup", Handler: s.handleSetupGet},
		{Pattern: "POST /api/setup", Handler: s.handleSetupCreateFirstUser},
	}
}

func userJSON(user auth.User) model.User {
	return model.User{
		Name:         user.Name,
		EmailAddress: user.EmailAddress,
		DisplayName:  user.DisplayName(),
		Role:         user.Role,
	}
}

// authFailure is the answer for an auth error no route looks at more closely.
func authFailure(err error) error {
	if errors.Is(err, auth.ErrPasswordBusy) {
		return httpapi.ErrBusy
	}
	return err
}

// handleSessionGet is the signed-in user.
func (s *AppState) handleSessionGet(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.SessionInfo{
		User:    userJSON(me.User),
		Version: proto.Version(),
	})
}

func (s *AppState) handleSessionSignIn(w http.ResponseWriter, r *http.Request) error {
	input, err := httpapi.ReadJSON[model.SignInRequest](r)
	if err != nil {
		return err
	}
	from := clientAddress(r)
	if wait := s.signIns.Wait(from, input.EmailAddress, time.Now()); wait > 0 {
		return tooManySignIns(wait)
	}
	user, err := s.Auth.Authenticate(r.Context(), input.EmailAddress, input.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		s.signIns.Failed(from, input.EmailAddress, time.Now())
		// After the answer is built, and apart from it, so a real email costs no more time.
		answer := httpapi.ErrMessage(http.StatusUnauthorized, "Try another email address or password.")
		go s.signInFailed(input.EmailAddress)
		return answer
	}
	if err != nil {
		return authFailure(err)
	}
	s.signIns.SignedIn(from, input.EmailAddress)
	cookie, err := s.startSession(r.Context(), user, map[string]any{})
	if err != nil {
		return err
	}
	writeCookie(w, http.StatusNoContent, cookie)
	return nil
}

// tooManySignIns is the answer to an address that must wait, in whole minutes for people.
func tooManySignIns(wait time.Duration) error {
	when := "in a minute"
	if minutes := int(math.Ceil(wait.Minutes())); minutes > 1 {
		when = fmt.Sprintf("in %d minutes", minutes)
	}
	return &httpapi.Error{
		Status:     http.StatusTooManyRequests,
		Message:    "Too many failed sign-ins from your address. Try again " + when + ".",
		RetryAfter: wait.Truncate(time.Second) + time.Second,
	}
}

// signInFailed records a wrong password for a real email, for no one else; the person
// who typed it is unknown.
func (s *AppState) signInFailed(email string) {
	ctx := context.Background()
	user, err := s.Auth.FindByEmail(ctx, email)
	if err != nil {
		slog.Warn("find the user of a failed sign-in", "error", err.Error())
		return
	}
	if user == nil {
		return
	}
	actor := audit.Actor{UserID: nil, Label: user.DisplayName()}
	err = audit.RecordAlone(ctx, s.Store, actor, "session.sign_in_failed",
		audit.NewTarget("user", user.ID), map[string]any{})
	if err != nil {
		slog.Warn("record a failed sign-in", "error", err.Error())
	}
}

func (s *AppState) handleSessionSignOut(w http.ResponseWriter, r *http.Request) error {
	if me := callerOf(r); me != nil {
		if err := s.Auth.EndSession(r.Context(), me.User, me.Session.ID); err != nil {
			return err
		}
		// Its open streams close too, not at their next reconnect.
		s.Live.EndSession(me.Session.ID)
	}
	writeCookie(w, http.StatusNoContent, s.Auth.ClearedCookie())
	return nil
}

// handleSetupGet says whether first run is still open.
func (s *AppState) handleSetupGet(w http.ResponseWriter, r *http.Request) error {
	hasUser, err := s.Auth.HasUser(r.Context())
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.FirstRunState{
		Open:    !hasUser,
		Version: proto.Version(),
	})
}

// handleSetupCreateFirstUser creates the first user and signs in.
func (s *AppState) handleSetupCreateFirstUser(w http.ResponseWriter, r *http.Request) error {
	input, err := httpapi.ReadJSON[auth.FirstRunRequest](r)
	if err != nil {
		return err
	}
	user, err := s.Auth.CreateFirstUser(r.Context(), input)
	if errors.Is(err, auth.ErrFirstRunClosed) {
		return httpapi.ErrMessage(http.StatusConflict, "Meridian is already set up.")
	}
	if err != nil {
		return authFailure(err)
	}
	cookie, err := s.startSession(r.Context(), user, map[string]any{"setup": true})
	if err != nil {
		return err
	}
	writeCookie(w, http.StatusCreated, cookie)
	return nil
}

// startSession starts a session for the user, recorded with details unless they are nil: its cookie.
func (s *AppState) startSession(ctx context.Context, user auth.User, details map[string]any) (string, error) {
	session, token, err := s.Auth.StartSession(ctx, user, details)
	if err != nil {
		return "", err
	}
	return s.Auth.SessionCookie(session, token), nil
}

// writeCookie answers status with no body, setting the cookie.
func writeCookie(w http.ResponseWriter, status int, cookie string) {
	w.Header().Set("Set-Cookie", cookie)
	w.WriteHeader(status)
}
