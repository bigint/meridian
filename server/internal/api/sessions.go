package api

import (
	"context"
	"database/sql"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/store/db"
)

// ListSessions is the signed-in user's sessions that haven't lapsed, most
// recently used first, with the browser and address each signed in from
// (null for sessions made before Meridian kept them).
func (s *server) ListSessions(ctx context.Context, _ ListSessionsRequestObject) (ListSessionsResponseObject, error) {
	user, _ := UserFrom(ctx)
	current, _ := SessionFrom(ctx)
	rows, err := db.New(s.Store.ReadDB()).ListSessionsOfUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	out := SessionList{Sessions: []SignedInSession{}}
	for _, r := range rows {
		sess := auth.Session{ID: r.ID, UserID: r.UserID, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
		if now.After(sess.ExpiresAt()) {
			continue
		}
		out.Sessions = append(out.Sessions, SignedInSession{
			Id: r.ID, Current: r.ID == current.ID, CreatedAt: r.CreatedAt.Time.UTC(), LastSeenAt: r.UpdatedAt.Time.UTC(),
			UserAgent: nullString(r.UserAgent), Ip: nullString(r.Ip),
		})
	}
	return ListSessions200JSONResponse(out), nil
}

// DeleteSession signs one of the user's other sessions out, closing its
// open streams too.
func (s *server) DeleteSession(ctx context.Context, req DeleteSessionRequestObject) (DeleteSessionResponseObject, error) {
	user, _ := UserFrom(ctx)
	if current, _ := SessionFrom(ctx); current.ID == req.Id {
		return DeleteSession409JSONResponse{Error: "That's this session. Sign out instead."}, nil
	}
	var n int64
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		n, err = db.New(tx).DeleteSessionOfUser(ctx, db.DeleteSessionOfUserParams{ID: req.Id, UserID: user.ID})
		return err
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return DeleteSession404JSONResponse{Error: "Not found."}, nil
	}
	if s.Live != nil {
		s.Live.EndSession(req.Id)
	}
	return DeleteSession204Response{}, nil
}
