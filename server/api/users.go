package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) usersRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/users", Handler: s.handleUsersList},
		{Pattern: "POST /api/invites", Handler: s.handleInviteCreate},
		{Pattern: "DELETE /api/invites/{id}", Handler: s.handleInviteRevoke},
		{Pattern: "DELETE /api/users/{id}", Handler: s.handleUserRemove},
		{Pattern: "PUT /api/users/{id}/role", Handler: s.handleUserSetRole},
		{Pattern: "POST /api/users/{id}/reset-link", Handler: s.handleResetLinkCreate},
		{Pattern: "GET /api/links/{token}", Handler: s.handleLinkGet},
		{Pattern: "POST /api/links/{token}", Handler: s.handleLinkAccept},
	}
}

const msgLinkGone = "This link has expired or was used."

func userFailure(err error) error {
	var refused *auth.Refused
	if errors.As(err, &refused) {
		return httpapi.ErrMessage(http.StatusForbidden, refused.Message)
	}
	var conflict *auth.Conflict
	if errors.As(err, &conflict) {
		return httpapi.ErrMessage(http.StatusConflict, conflict.Message)
	}
	switch {
	case errors.Is(err, auth.ErrNoLink):
		return httpapi.ErrMessage(http.StatusNotFound, msgLinkGone)
	case errors.Is(err, auth.ErrNoInvite):
		return httpapi.ErrNotFound("invite")
	case errors.Is(err, auth.ErrNoUser):
		return httpapi.ErrNotFound("user")
	}
	return authFailure(err)
}

// siteURL is Meridian's own address, without a trailing slash.
func siteURL(cfg *config.Config) string {
	return strings.TrimRight(cfg.URL.String(), "/")
}

func linkURL(cfg *config.Config, path string, token string) string {
	return fmt.Sprintf("%s/%s/%s", siteURL(cfg), path, token)
}

// handleUsersList lists the users and open invites.
func (s *AppState) handleUsersList(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	rows, err := s.Store.Read().Query(ctx,
		`SELECT users.id, users.name, users.email_address,
                COALESCE(users.name, users.email_address) AS display_name, users.role,
                users.last_seen_at,
                users.id = $1 AS is_you
         FROM users ORDER BY users.created_at, users.id`,
		me.User.ID)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.UserRow, error) {
		var u model.UserRow
		err := row.Scan(&u.ID, &u.Name, &u.EmailAddress, &u.DisplayName, &u.Role, &u.LastSeenAt, &u.IsYou)
		return u, err
	})
	if err != nil {
		return err
	}
	rows, err = s.Store.Read().Query(ctx,
		`SELECT user_links.id, user_links.email_address, user_links.role,
                COALESCE(users.name, users.email_address) AS created_by, user_links.expires_at
         FROM user_links LEFT JOIN users ON users.id = user_links.created_by
         WHERE user_links.kind = 'invite' AND user_links.expires_at > $1 AND `+
			auth.MakerAllows+
			` ORDER BY user_links.id`,
		store.Now())
	if err != nil {
		return err
	}
	invites, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.InviteRow, error) {
		var i model.InviteRow
		err := row.Scan(&i.ID, &i.EmailAddress, &i.Role, &i.CreatedBy, &i.ExpiresAt)
		return i, err
	})
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.UserList{Users: users, Invites: invites})
}

// emailLink emails a link when an SMTP server is set: whether it went, and why not when
// it was set and didn't.
func (s *AppState) emailLink(ctx context.Context, to string, subject string, body string) (bool, *string) {
	sent, err := notify.SendEmail(ctx, s.Store, s.Vault, to, subject, body)
	if err == nil {
		return sent, nil
	}
	var refused *notify.Refused
	if errors.As(err, &refused) {
		message := refused.Message
		return false, &message
	}
	slog.Warn("email a link", "error", err.Error())
	message := "Meridian couldn't read its email settings"
	return false, &message
}

// handleInviteCreate makes an invite link, and emails it when an SMTP server is set.
func (s *AppState) handleInviteCreate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.InviteRequest](r)
	if err != nil {
		return err
	}
	user := me.User
	token, err := s.Auth.CreateInvite(r.Context(), user, input.EmailAddress, input.Role)
	if err != nil {
		return userFailure(err)
	}
	url := linkURL(s.Config, "join", token)
	to := strings.ToLower(strings.TrimSpace(input.EmailAddress))
	emailed, emailError := s.emailLink(r.Context(), to,
		fmt.Sprintf("%s invited you to Meridian", user.DisplayName()),
		inviteEmail(s.Config, user, input.Role, url))
	return httpapi.WriteJSON(w, http.StatusCreated, model.LinkSent{
		URL:        url,
		Emailed:    emailed,
		EmailError: emailError,
	})
}

func inviteEmail(cfg *config.Config, by auth.User, role auth.Role, url string) string {
	var named string
	switch role {
	case auth.RoleOwner:
		named = "an owner"
	case auth.RoleAdmin:
		named = "an admin"
	case auth.RoleMember:
		named = "a member"
	case auth.RoleViewer:
		named = "a viewer"
	}
	return fmt.Sprintf("%s invited you to Meridian at %s as %s.\n\n"+
		"Open this link to choose your password and sign in:\n\n%s\n\n"+
		"The link works once and lasts 7 days.\n",
		by.DisplayName(), siteURL(cfg), named, url)
}

// handleInviteRevoke takes an invite back.
func (s *AppState) handleInviteRevoke(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	if err := s.Auth.RevokeInvite(r.Context(), me.User, id); err != nil {
		return userFailure(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleUserSetRole changes a user's role.
func (s *AppState) handleUserSetRole(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.RoleRequest](r)
	if err != nil {
		return err
	}
	from, err := s.Auth.SetRole(r.Context(), me.User, id, input.Role)
	if err != nil {
		return userFailure(err)
	}
	if from != input.Role {
		var to string
		err := s.Store.Read().QueryRow(r.Context(),
			"SELECT email_address FROM users WHERE id = $1", id).Scan(&to)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		default:
			s.Notifier().RoleChanged(to, me.User.DisplayName(), from, input.Role)
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleUserRemove removes a user; their open streams close now.
func (s *AppState) handleUserRemove(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ended, err := s.Auth.RemoveUser(r.Context(), me.User, id)
	if err != nil {
		return userFailure(err)
	}
	s.hangUp(ended)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleResetLinkCreate makes a password reset link for a user, and emails it to them when an
// SMTP server is set.
func (s *AppState) handleResetLinkCreate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	token, to, err := s.Auth.CreateResetLink(r.Context(), me.User, id)
	if err != nil {
		return userFailure(err)
	}
	url := linkURL(s.Config, "reset", token)
	body := fmt.Sprintf("%s made you a link to set a new password for Meridian at %s.\n\n"+
		"Open it to choose your new password:\n\n%s\n\n"+
		"The link works once and lasts 7 days. Setting a password signs you out everywhere.\n",
		me.User.DisplayName(), siteURL(s.Config), url)
	emailed, emailError := s.emailLink(r.Context(), to, "Set a new password for Meridian", body)
	return httpapi.WriteJSON(w, http.StatusCreated, model.LinkSent{
		URL:        url,
		Emailed:    emailed,
		EmailError: emailError,
	})
}

// handleLinkGet says what a link is for.
func (s *AppState) handleLinkGet(w http.ResponseWriter, r *http.Request) error {
	link, err := s.Auth.FindLink(r.Context(), r.PathValue("token"))
	if err != nil {
		return userFailure(err)
	}
	if link == nil {
		return httpapi.ErrMessage(http.StatusNotFound, msgLinkGone)
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.LinkInfo{Kind: link.Kind, EmailAddress: link.EmailAddress})
}

// handleLinkAccept uses a link: joins or sets a new password, and signs in.
func (s *AppState) handleLinkAccept(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	input, err := httpapi.ReadJSON[model.AcceptLinkRequest](r)
	if err != nil {
		return err
	}
	link, err := s.Auth.FindLink(r.Context(), token)
	if err != nil {
		return userFailure(err)
	}
	reset := link != nil && link.Kind == "reset"
	user, ended, err := s.Auth.AcceptLink(r.Context(), token, input.Name, input.Password)
	if err != nil {
		return userFailure(err)
	}
	s.hangUp(ended)
	if reset {
		s.Notifier().PasswordChanged(user.EmailAddress)
	}
	cookie, err := s.startSession(r.Context(), user.ID)
	if err != nil {
		return err
	}
	writeCookie(w, http.StatusNoContent, cookie)
	return nil
}

func (s *AppState) hangUp(sessions []uuid.UUID) {
	for _, id := range sessions {
		s.Live.EndSession(id)
	}
}
