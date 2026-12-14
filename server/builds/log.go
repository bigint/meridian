package builds

// An empty post is the builder's heartbeat.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/store"
)

// hearEvery: a builder posts every second, but a quiet build only fails after minutes.
const hearEvery = 30 * time.Second

// handleLog: 409 tells the builder to stop. Each build locks only itself, so builds post side
// by side.
func (s *Handler) handleLog(w http.ResponseWriter, r *http.Request, builder builder) error {
	ctx := r.Context()
	d, err := s.claimed(r, builder)
	if err != nil {
		return err
	}
	chunk, err := httpapi.ReadBody(r, proto.MaxLogPost)
	if errors.Is(err, httpapi.ErrTooLarge) {
		return httpapi.ErrMessage(http.StatusRequestEntityTooLarge, "Send at most 64 KiB of log at a time.")
	}
	if err != nil {
		return httpapi.ErrMessage(http.StatusBadRequest, "The log couldn't be read.")
	}
	if d.Status != deploy.StatusBuilding {
		return stopped(d.Status)
	}
	text := withoutNul(strings.ToValidUTF8(string(chunk), "\uFFFD"))
	now := store.Now()
	if text == "" {
		due := d.HeardAt == nil || now.Sub(*d.HeardAt) >= hearEvery
		if due {
			tx, err := s.Store.WriteIn(ctx, store.ScopeBuild(d.ID))
			if err != nil {
				return err
			}
			defer tx.Rollback(ctx)
			heard, err := tx.Exec(ctx,
				"UPDATE deployments SET heard_at = $1 WHERE id = $2 AND status = 'building'",
				now, d.ID)
			if err != nil {
				return err
			}
			if heard.RowsAffected() == 0 {
				return stoppedNow(ctx, tx, d.ID)
			}
			if err := tx.Commit(ctx); err != nil {
				return err
			}
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}

	tx, err := s.Store.WriteIn(ctx, store.ScopeBuild(d.ID))
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	posted, err := deploy.Post(ctx, tx, d.ID, text, now)
	if err != nil {
		return err
	}
	if !posted {
		return stoppedNow(ctx, tx, d.ID)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.BuildLog(d.ID, text)
	w.WriteHeader(http.StatusOK)
	return nil
}

// stoppedNow answers 409 with the status the build has stopped at.
func stoppedNow(ctx context.Context, db store.DB, id uuid.UUID) error {
	var status deploy.Status
	if err := db.QueryRow(ctx, "SELECT status FROM deployments WHERE id = $1", id).Scan(&status); err != nil {
		return err
	}
	return stopped(status)
}

// stopped is the 409 that tells the builder to stop.
func stopped(status deploy.Status) error {
	return httpapi.ErrMessage(http.StatusConflict, fmt.Sprintf("This build is %s.", status))
}
