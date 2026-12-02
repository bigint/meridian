package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/bigint/meridian/server/internal/builds"
	"github.com/bigint/meridian/server/internal/store/db"
)

// BuildCanceller ends a queued or running build: *builds.Runner, whose
// Cancel answers builds.ErrNotCancellable for a finished one.
type BuildCanceller interface {
	Cancel(buildID int64) error
}

func (s *server) CancelBuild(ctx context.Context, req CancelBuildRequestObject) (CancelBuildResponseObject, error) {
	if _, err := db.New(s.Store.ReadDB()).GetBuild(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return CancelBuild404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, fmt.Errorf("get build: %w", err)
	}
	if s.Builds == nil {
		return nil, errors.New("cancel build: no build runner")
	}
	err := s.Builds.Cancel(req.Id)
	if errors.Is(err, builds.ErrNotCancellable) {
		return CancelBuild409JSONResponse{Error: "The build has finished."}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return CancelBuild204Response{}, nil
}

func (s *server) BuildLog(ctx context.Context, req BuildLogRequestObject) (BuildLogResponseObject, error) {
	b, err := db.New(s.Store.ReadDB()).GetBuild(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return BuildLog404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, fmt.Errorf("get build: %w", err)
	}
	return BuildLog200TextResponse(b.Log), nil
}
