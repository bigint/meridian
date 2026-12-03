package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// now is the server's clock, or the wall clock when Deps has none.
func (s *server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// account returns the install's one account row, creating it on first use.
func (s *server) account(ctx context.Context) (db.Account, error) {
	row, err := db.New(s.Store.ReadDB()).GetAccount(ctx)
	if !errors.Is(err, sql.ErrNoRows) {
		return row, err
	}
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var err error
		if row, err = q.GetAccount(ctx); !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		at := store.Time{Time: s.now().UTC().Truncate(time.Microsecond)}
		row, err = q.CreateAccount(ctx, db.CreateAccountParams{CreatedAt: at, UpdatedAt: at})
		return err
	})
	if err != nil {
		return db.Account{}, fmt.Errorf("find the account: %w", err)
	}
	return row, nil
}

func (s *server) GetSettings(ctx context.Context, _ GetSettingsRequestObject) (GetSettingsResponseObject, error) {
	user, _ := UserFrom(ctx)
	acct, err := s.account(ctx)
	if err != nil {
		return nil, err
	}
	out := GetSettings200JSONResponse{User: userJSON(user)}
	if acct.LocationName.Valid {
		out.Account.LocationName = &acct.LocationName.String
	}
	if acct.Latitude.Valid {
		out.Account.Latitude = &acct.Latitude.Float64
	}
	if acct.Longitude.Valid {
		out.Account.Longitude = &acct.Longitude.Float64
	}

	// The App Meridian made for itself comes first; the environment's
	// settings are the fallback.
	app, err := github.LoadApp(ctx, s.Store, s.Vault)
	switch {
	case err == nil:
		id := strconv.FormatInt(app.ID, 10)
		out.Connections.Github.Mode, out.Connections.Github.AppId = GitHubConnectionModeApp, &id
	case !errors.Is(err, github.ErrNoApp):
		return nil, err
	default:
		out.Connections.Github.Mode = GitHubConnectionMode(s.GitHub.Mode())
		if s.GitHub.Mode() == githost.ModeApp {
			out.Connections.Github.AppId = &s.GitHub.AppID
		}
	}
	return out, nil
}

func (s *server) UpdateAccountSettings(ctx context.Context, req UpdateAccountSettingsRequestObject) (UpdateAccountSettingsResponseObject, error) {
	user, _ := UserFrom(ctx)
	var in AccountSettingsRequest
	if req.Body != nil {
		in = *req.Body
	}
	invalid := auth.ValidationError{Fields: requireKeys(
		nullable("location_name", in.LocationName), nullable("latitude", in.Latitude), nullable("longitude", in.Longitude),
	)}
	if len(invalid.Fields) > 0 {
		return UpdateAccountSettings422JSONResponse{Errors: invalid.Fields}, nil
	}
	if in.Latitude.Value != nil && (*in.Latitude.Value < -90 || *in.Latitude.Value > 90) {
		invalid.Fields["latitude"] = []string{"must be in -90..90"}
	}
	if in.Longitude.Value != nil && (*in.Longitude.Value < -180 || *in.Longitude.Value > 180) {
		invalid.Fields["longitude"] = []string{"must be in -180..180"}
	}
	if len(invalid.Fields) > 0 {
		return UpdateAccountSettings422JSONResponse{Errors: invalid.Fields}, nil
	}

	acct, err := s.account(ctx)
	if err != nil {
		return nil, err
	}
	arg := db.UpdateAccountParams{ID: acct.ID}
	// A blank name and a null coordinate clear what was stored.
	if name := strings.TrimSpace(in.LocationName.orZero()); name != "" {
		arg.LocationName = sql.NullString{String: name, Valid: true}
	}
	if in.Latitude.Value != nil {
		arg.Latitude = sql.NullFloat64{Float64: *in.Latitude.Value, Valid: true}
	}
	if in.Longitude.Value != nil {
		arg.Longitude = sql.NullFloat64{Float64: *in.Longitude.Value, Valid: true}
	}
	at := s.now().UTC().Truncate(time.Microsecond)
	arg.UpdatedAt = store.Time{Time: at}
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.UpdateAccount(ctx, arg); err != nil {
			return fmt.Errorf("update the account: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action:  "settings.updated",
			ActorID: user.ID,
			Subject: &events.Subject{Type: "Account", ID: acct.ID},
			Details: store.Details{"summary": "Updated settings"},
			At:      at,
		})
	})
	if err != nil {
		return nil, err
	}
	return UpdateAccountSettings204Response{}, nil
}

func (s *server) UpdateUserSettings(ctx context.Context, req UpdateUserSettingsRequestObject) (UpdateUserSettingsResponseObject, error) {
	user, _ := UserFrom(ctx)
	sess, _ := SessionFrom(ctx)
	var in UserSettingsRequest
	if req.Body != nil {
		in = *req.Body
	}
	if errs := requireKeys(required("name", in.Name), required("email_address", in.EmailAddress), required("password", in.Password)); len(errs) > 0 {
		return UpdateUserSettings422JSONResponse{Errors: errs}, nil
	}
	_, err := s.Auth.UpdateUser(ctx, user.ID, sess.ID, auth.UserUpdate{
		Name:         in.Name.orZero(),
		EmailAddress: in.EmailAddress.orZero(),
		Password:     in.Password.orZero(),
	})
	var invalid auth.ValidationError
	switch {
	case errors.As(err, &invalid):
		return UpdateUserSettings422JSONResponse{Errors: invalid.Fields}, nil
	case err != nil:
		return nil, err
	}
	// A new password signed every other session out: their streams close too.
	if strings.TrimSpace(in.Password.orZero()) != "" && s.Live != nil {
		s.Live.EndOtherSessions(user.ID, sess.ID)
	}
	return UpdateUserSettings204Response{}, nil
}
