package github

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/tasks"
)

const (
	// keepFor is well inside the ten seconds GitHub waits for an answer.
	keepFor = 5 * time.Second
	// lookForPushes is how soon a push put off, or kept by another replica, is taken up.
	lookForPushes = 5 * time.Second
	// firstWait doubles with each failure, up to longestWait.
	firstWait   = 15 * time.Second
	longestWait = 10 * time.Minute
	// dropAfter: by then someone has pushed again or deployed by hand.
	dropAfter = 24 * time.Hour
)

// keep writes a push down for answerPushes. No lock, since nothing else reads them: the answer to
// GitHub never waits for a deploy.
func (s *Handler) keep(ctx context.Context, push push) error {
	ctx, cancel := context.WithTimeout(ctx, keepFor)
	defer cancel()
	_, err := s.Store.Notes().Exec(ctx,
		"INSERT INTO pushes (repo, branch, before, after, message) VALUES ($1, $2, $3, $4, $5)",
		push.Repo, push.Branch, push.Before, push.After, push.Message)
	if err != nil {
		return err
	}
	select {
	case s.kept <- struct{}{}:
	default:
	}
	return nil
}

// spawnPushes answers the pushes kept, one at a time.
func spawnPushes(s *Handler, t *tasks.Tasks) {
	group := t.Group("github pushes")
	ctx := group.Context()
	group.Go(func() {
		look := time.NewTicker(lookForPushes)
		defer look.Stop()
		for {
			if err := s.answerPushes(ctx); err != nil && ctx.Err() == nil {
				slog.Error("read the pushes to answer", "error", err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-s.kept:
			case <-look.C:
			}
		}
	})
}

// answerPushes answers every push due, oldest first. One answered twice, by two replicas or after
// a restart, finds its head recorded and changes nothing.
func (s *Handler) answerPushes(ctx context.Context) error {
	for {
		var id uuid.UUID
		var next push
		var tries int
		var old bool
		err := s.Store.Read().QueryRow(ctx,
			`SELECT id, repo, branch, before, after, message, tries, received_at < now() - $1::interval
               FROM pushes WHERE next_try_at <= now() ORDER BY id LIMIT 1`, dropAfter).
			Scan(&id, &next.Repo, &next.Branch, &next.Before, &next.After, &next.Message, &tries, &old)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		failed := s.answerPush(ctx, next)
		if ctx.Err() != nil {
			// Stopping: the next Meridian answers it.
			return ctx.Err()
		}
		if failed == nil || old {
			if failed != nil {
				slog.Error("gave up on a push", "repo", next.Repo, "branch", next.Branch, "sha", next.After, "error", failed.Error())
			}
			if _, err := s.Store.Notes().Exec(ctx, "DELETE FROM pushes WHERE id = $1", id); err != nil {
				return err
			}
			continue
		}
		wait := min(firstWait<<min(tries, 10), longestWait)
		slog.Warn("answer a push; trying again", "repo", next.Repo, "branch", next.Branch, "sha", next.After,
			"in", wait.String(), "error", failed.Error())
		_, err = s.Store.Notes().Exec(ctx,
			"UPDATE pushes SET tries = tries + 1, next_try_at = now() + $1::interval WHERE id = $2", wait, id)
		if err != nil {
			return err
		}
	}
}

// answerPush turns a panic into a failure: the push is kept, so a crash would come back with it.
func (s *Handler) answerPush(ctx context.Context, push push) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panicked: %v\n%s", recovered, debug.Stack())
		}
	}()
	return s.onPush(ctx, push)
}
