// The `account` table holds the hub's location.

package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) settingsRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/settings", Handler: s.handleSettingsGet},
		{Pattern: "PUT /api/settings/location", Handler: s.handleSettingsHubLocation},
		{Pattern: "PUT /api/settings/user", Handler: s.handleSettingsUser},
	}
}

// loadHubLocation is the hub's location, from the one account row.
func loadHubLocation(ctx context.Context, db store.DB) (model.HubLocation, error) {
	var location model.HubLocation
	err := db.QueryRow(ctx, "SELECT location_name, latitude, longitude FROM account WHERE id = 1").
		Scan(&location.LocationName, &location.Latitude, &location.Longitude)
	return location, err
}

// handleSettingsGet is the hub's location.
func (s *AppState) handleSettingsGet(w http.ResponseWriter, r *http.Request) error {
	location, err := loadHubLocation(r.Context(), s.Store.Read())
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.Settings{Location: location})
}

// handleSettingsHubLocation saves the hub's location.
func (s *AppState) handleSettingsHubLocation(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.HubLocation](r)
	if err != nil {
		return err
	}
	invalid := form.FieldErrors{}
	checkCoordinates(&invalid, input.Latitude, input.Longitude)
	if err := invalid.Err(); err != nil {
		return err
	}

	// A blank name clears it, as a null does.
	var locationName *string
	if input.LocationName != nil {
		if name := strings.TrimSpace(*input.LocationName); name != "" {
			locationName = &name
		}
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx,
		`UPDATE account SET location_name = $1, latitude = $2, longitude = $3, updated_at = $4
         WHERE id = 1`,
		locationName, input.Latitude, input.Longitude, now)
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "settings.location", audit.Target{},
		map[string]any{"latitude": input.Latitude, "longitude": input.Longitude})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleSettingsUser saves the signed-in user's name, email address and password.
func (s *AppState) handleSettingsUser(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[auth.UserSettingsRequest](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	newPassword := strings.TrimSpace(input.Password) != ""
	oldEmail := me.User.EmailAddress
	updated, ended, err := s.Auth.UpdateUser(ctx, me.User.ID, me.Session.ID, input)
	if err != nil {
		return authFailure(err)
	}
	// A new password signed every other session of this user out: their streams close too.
	s.hangUp(ended)
	err = audit.RecordAlone(ctx, s.Store, updated.Actor(), "settings.user",
		audit.NewTarget("user", updated.ID), map[string]any{
			"email_changed":    updated.EmailAddress != oldEmail,
			"password_changed": newPassword,
		})
	if err != nil {
		return err
	}
	if updated.EmailAddress != oldEmail {
		s.Notifier().EmailChanged(oldEmail, updated.EmailAddress)
	}
	if newPassword {
		s.Notifier().PasswordChanged(updated.EmailAddress)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
