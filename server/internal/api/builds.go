package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/bigint/meridian/server/internal/builds"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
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

// errRebuildRefused carries a rebuild's 409 answer out of its transaction.
type errRebuildRefused struct{ why string }

func (e errRebuildRefused) Error() string { return e.why }

// RebuildBuild queues a failed or cancelled build again, at its commit. It
// is refused while a newer build of the image in the project is queued,
// building or pushed, which the rebuild would undo; the project's older
// queued builds of the image are cancelled, as a new commit's build cancels
// them.
func (s *server) RebuildBuild(ctx context.Context, req RebuildBuildRequestObject) (RebuildBuildResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		b, err := q.GetBuild(ctx, req.Id)
		if err != nil {
			return err
		}
		if b.Status != "failed" && b.Status != "cancelled" {
			return errRebuildRefused{fmt.Sprintf("The build is %s: only a failed or cancelled build can be rebuilt.", b.Status)}
		}
		newer, err := q.NewerLiveBuild(ctx, db.NewerLiveBuildParams{ProjectID: b.ProjectID, Image: b.Image, ID: b.ID})
		if err == nil {
			return errRebuildRefused{fmt.Sprintf("A newer build of %s, %s, is %s: rebuilding %s would replace it with an older commit.", b.Image, newer.Tag, newer.Status, b.Tag)}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("find a newer build: %w", err)
		}
		n, err := q.RequeueBuild(ctx, b.ID)
		if err != nil {
			return fmt.Errorf("requeue build: %w", err)
		}
		if n == 0 {
			return errRebuildRefused{"The build has changed. Reload the page."}
		}
		now := s.clock()
		if err := q.SupersedeQueuedBuilds(ctx, db.SupersedeQueuedBuildsParams{
			Error:      sql.NullString{String: "superseded by " + b.Tag, Valid: true},
			FinishedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true},
			ProjectID:  b.ProjectID, Image: b.Image, CommitSha: b.CommitSha,
		}); err != nil {
			return fmt.Errorf("supersede queued builds: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action: "build.rebuild", ActorID: u.ID, Subject: &events.Subject{Type: "Project", ID: b.ProjectID},
			Details: store.Details{
				"summary":  fmt.Sprintf("Queued %s:%s to build again", b.Image, b.Tag),
				"build_id": b.ID, "image": b.Image, "commit_sha": b.CommitSha, "was": b.Status,
			},
			At: now,
		})
	})
	var refused errRebuildRefused
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return RebuildBuild404JSONResponse{Error: "Not found."}, nil
	case errors.As(err, &refused):
		return RebuildBuild409JSONResponse{Error: refused.why}, nil
	case err != nil:
		return nil, err
	}
	s.changed()
	return RebuildBuild204Response{}, nil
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
