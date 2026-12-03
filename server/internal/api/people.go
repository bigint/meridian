package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

func (s *server) ListPeople(ctx context.Context, _ ListPeopleRequestObject) (ListPeopleResponseObject, error) {
	me, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	q := db.New(s.Store.ReadDB())
	users, err := q.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	invites, err := q.ListOpenInvites(ctx, store.Time{Time: s.clock()})
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	out := People{Users: []Person{}, Invites: []OpenInvite{}}
	for _, u := range users {
		user := auth.User{ID: u.ID, Name: u.Name.String, EmailAddress: u.EmailAddress}
		out.Users = append(out.Users, Person{
			Id: u.ID, Name: user.Name, EmailAddress: u.EmailAddress, DisplayName: user.DisplayName(),
			CreatedAt: u.CreatedAt.Time.UTC(), You: u.ID == me.ID,
		})
	}
	for _, i := range invites {
		out.Invites = append(out.Invites, OpenInvite{Id: i.ID, Email: i.Email, CreatedAt: i.CreatedAt.Time.UTC(), ExpiresAt: i.ExpiresAt.Time.UTC()})
	}
	return ListPeople200JSONResponse(out), nil
}

func (s *server) CreateInvite(ctx context.Context, req CreateInviteRequestObject) (CreateInviteResponseObject, error) {
	me, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	row, token, err := s.Auth.CreateInvite(ctx, me.ID, deref(orZero(req.Body).Email))
	var invalid auth.ValidationError
	switch {
	case errors.As(err, &invalid):
		return CreateInvite422JSONResponse{Errors: invalid.Fields}, nil
	case err != nil:
		return nil, err
	}
	base := ""
	if s.Config.URL != nil {
		base = strings.TrimSuffix(s.Config.URL.String(), "/")
	}
	s.changed()
	return CreateInvite201JSONResponse{Id: row.ID, Url: base + "/invite/" + token}, nil
}

func (s *server) DeleteInvite(ctx context.Context, req DeleteInviteRequestObject) (DeleteInviteResponseObject, error) {
	var n int64
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		n, err = db.New(tx).DeleteInvite(ctx, req.Id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return DeleteInvite404JSONResponse{Error: "Not found."}, nil
	}
	s.changed()
	return DeleteInvite204Response{}, nil
}

func (s *server) AcceptInvite(ctx context.Context, req AcceptInviteRequestObject) (AcceptInviteResponseObject, error) {
	in := orZero(req.Body)
	user, err := s.Auth.AcceptInvite(ctx, auth.Invitation{Token: deref(in.Token), Name: deref(in.Name), Password: deref(in.Password)})
	var invalid auth.ValidationError
	switch {
	case errors.Is(err, auth.ErrInviteGone):
		return AcceptInvite410JSONResponse{Error: "This invite has been used, withdrawn or has expired. Ask for a new one."}, nil
	case errors.As(err, &invalid):
		return AcceptInvite422JSONResponse{Errors: invalid.Fields}, nil
	case err != nil:
		return nil, err
	}
	r := requestFrom(ctx)
	sess, err := s.Auth.StartSession(ctx, user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		return nil, err
	}
	s.changed()
	return AcceptInvite201Response{Headers: AcceptInvite201ResponseHeaders{SetCookie: s.sessionCookie(sess)}}, nil
}

func (s *server) RemoveUser(ctx context.Context, req RemoveUserRequestObject) (RemoveUserResponseObject, error) {
	me, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	switch err := s.Auth.RemoveUser(ctx, me.ID, req.Id); {
	case errors.Is(err, auth.ErrRemoveSelf):
		return RemoveUser422JSONResponse{Error: "You can't remove yourself. Ask someone else to."}, nil
	case errors.Is(err, auth.ErrNoUser):
		return RemoveUser404JSONResponse{Error: "Not found."}, nil
	case err != nil:
		return nil, err
	}
	s.changed()
	return RemoveUser204Response{}, nil
}
