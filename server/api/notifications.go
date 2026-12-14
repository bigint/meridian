// Notification channels: one route to read them all, and for each kind one to set or remove it and
// one to test it before it's saved. And each user's own switches for what they hear about a
// project.

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) notificationsRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/notifications", Handler: s.handleNotificationsGet},
		{Pattern: "PUT /api/notifications/email", Handler: s.handleNotificationsEmailSave},
		{Pattern: "DELETE /api/notifications/email", Handler: s.handleNotificationsEmailRemove},
		{Pattern: "POST /api/notifications/email/test", Handler: s.handleNotificationsEmailTest},
		{Pattern: "GET /api/projects/{id}/notifications", Handler: s.handleProjectNotificationsGet},
		{Pattern: "PUT /api/projects/{id}/notifications", Handler: s.handleProjectNotificationsSet},
	}
}

// handleProjectNotificationsGet is your own switches for what you hear about a project, and
// whether email is set.
func (s *AppState) handleProjectNotificationsGet(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	if err := projectExists(ctx, s.Store.Read(), id); err != nil {
		return err
	}
	switches, err := notify.LoadSwitches(ctx, s.Store.Read(), id, me.User.ID)
	if err != nil {
		return err
	}
	channel, err := notify.LoadEmail(ctx, s.Store.Read())
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ProjectNotifications{
		Switches: switches,
		EmailSet: channel != nil,
	})
}

// handleProjectNotificationsSet sets your own switches for a project; any role may.
func (s *AppState) handleProjectNotificationsSet(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	switches, err := httpapi.ReadJSON[notify.Switches](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if err := projectExists(ctx, s.Store.Read(), id); err != nil {
		return err
	}
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := notify.SetSwitches(ctx, tx, id, me.User.ID, switches, store.Now()); err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.notifications",
		audit.NewTarget("project", id), switches)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleNotificationsGet is every kind of channel, and how each is set.
func (s *AppState) handleNotificationsGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := admin(r); err != nil {
		return err
	}
	channel, err := notify.LoadEmail(r.Context(), s.Store.Read())
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	var email *model.EmailChannel
	if channel != nil {
		email = &model.EmailChannel{
			PasswordSet: channel.HasSecret(),
			Host:        channel.Settings.Host,
			Port:        channel.Settings.Port,
			Username:    channel.Settings.Username,
			FromAddress: channel.Settings.FromAddress,
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.Notifications{Email: email})
}

// channelFailure: a refusal is the form's to show; anything else is Meridian's.
func channelFailure(err error) error {
	var refused *notify.Refused
	if errors.As(err, &refused) {
		return form.Invalid("base", "The server refused it: "+refused.Message)
	}
	return httpapi.ErrInternal(err)
}

// emailSettings is the settings an email form asks for, and the password: a blank
// one is the saved one.
func (s *AppState) emailSettings(ctx context.Context, input model.EmailChannelInput) (notify.Settings, *string, error) {
	errs := form.FieldErrors{}
	host := strings.TrimSpace(input.Host)
	if host == "" {
		errs.Add("host", "can't be blank")
	}
	portOK := input.Port > 0 && input.Port <= 65535
	if !portOK {
		errs.Add("port", "must be from 1 to 65535")
	}
	fromAddress := strings.TrimSpace(input.FromAddress)
	if _, ok := notify.Mailbox(fromAddress); !ok {
		errs.Add("from_address", "isn't an email address, like Meridian <meridian@example.com>")
	}
	var username *string
	if name := strings.TrimSpace(input.Username); name != "" {
		username = &name
	}
	var password *string
	if input.Password == "" {
		channel, err := notify.LoadEmail(ctx, s.Store.Read())
		if err != nil {
			return notify.Settings{}, nil, httpapi.ErrInternal(err)
		}
		if channel != nil {
			password, err = channel.Secret(s.Vault)
			if err != nil {
				return notify.Settings{}, nil, httpapi.ErrInternal(err)
			}
		}
	} else {
		given := input.Password
		password = &given
	}
	if username != nil && password == nil {
		errs.Add("password", "can't be blank")
	}
	if err := errs.Err(); err != nil {
		return notify.Settings{}, nil, err
	}
	settings := notify.Settings{
		Host:        host,
		Port:        uint16(input.Port),
		Username:    username,
		FromAddress: fromAddress,
	}
	return settings, password, nil
}

// handleNotificationsEmailTest sends a test email to the signed-in user through these settings,
// keeping nothing.
func (s *AppState) handleNotificationsEmailTest(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.EmailChannelInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	settings, password, err := s.emailSettings(ctx, input)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("This is a test email from Meridian at %s.\n\n"+
		"If you got it, email works: save the settings.\n", siteURL(s.Config))
	err = notify.Deliver(ctx, settings, password, me.User.EmailAddress,
		"Test email from Meridian", body)
	if err != nil {
		return channelFailure(err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.EmailTestSent{To: me.User.EmailAddress})
}

// handleNotificationsEmailSave checks the SMTP server takes the sign-in, then keeps it.
func (s *AppState) handleNotificationsEmailSave(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.EmailChannelInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	settings, password, err := s.emailSettings(ctx, input)
	if err != nil {
		return err
	}
	if err := notify.CheckEmail(ctx, settings, password); err != nil {
		return channelFailure(err)
	}
	// No username, no password to keep.
	var secret *string
	if settings.Username != nil {
		secret = password
	}

	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := notify.Save(ctx, tx, s.Vault, notify.KindEmail, settings, secret, store.Now()); err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "notifications.set", audit.Target{},
		map[string]any{"kind": notify.KindEmail.String(), "host": settings.Host, "port": settings.Port})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleNotificationsEmailRemove removes email; Meridian sends none after this.
func (s *AppState) handleNotificationsEmailRemove(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	return s.removeChannel(r.Context(), w, me.User, notify.KindEmail)
}

func (s *AppState) removeChannel(ctx context.Context, w http.ResponseWriter, user auth.User, kind notify.Kind) error {
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := notify.Remove(ctx, tx, kind); err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, user.Actor(), "notifications.delete", audit.Target{},
		map[string]any{"kind": kind.String()})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
