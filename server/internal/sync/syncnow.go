package sync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// maxSyncError is the most bytes of GitHub's message the project keeps.
const maxSyncError = 500

// SyncNow is what the scheduler runs: the repository, then the deploy
// workflow's runs. When GitHub fails, the project keeps why, and its page and
// the board say so, and SyncNow succeeds: the next try is 30 seconds away, and
// a failed run every 30 seconds would bury the ones worth reading. Any other
// error is returned.
func (s *Syncer) SyncNow(ctx context.Context, projectID int64, force bool) error {
	_, err := s.Sync(ctx, projectID, force)
	if err == nil {
		err = s.PollWorkflowRuns(ctx, projectID)
	}
	if err == nil {
		return s.reachedGitHost(ctx, projectID)
	}
	if failure, ok := errors.AsType[*githost.Error](err); ok {
		return s.missedGitHost(ctx, projectID, failure)
	}
	return err
}

// reachedGitHost: the repository was read just now. Column writes, which
// leave updated_at alone: these run every 30 seconds.
func (s *Syncer) reachedGitHost(ctx context.Context, projectID int64) error {
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).RecordChecked(ctx, db.RecordCheckedParams{
			CheckedAt: store.NullTime{Time: store.Time{Time: s.now()}, Valid: true}, ID: projectID,
		})
	})
	if err != nil {
		return fmt.Errorf("sync: record that project %d was read: %w", projectID, err)
	}
	return nil
}

// missedGitHost keeps GitHub's message on the project, and logs it, once per
// new message rather than every 30 seconds while it lasts. checked_at stays.
func (s *Syncer) missedGitHost(ctx context.Context, projectID int64, failure *githost.Error) error {
	message := keptMessage(failure.Message)
	var repo string
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		project, err := q.GetProject(ctx, projectID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if project.SyncError.Valid && project.SyncError.String == message {
			return nil
		}
		repo = project.RepoFullName
		return q.RecordSyncError(ctx, db.RecordSyncErrorParams{SyncError: sql.NullString{String: message, Valid: true}, ID: projectID})
	})
	if err != nil {
		return fmt.Errorf("sync: keep the error of project %d: %w", projectID, err)
	}
	if repo != "" {
		s.log().Warn("the Git host failed", "repository", repo, "message", message)
	}
	return nil
}

func (s *Syncer) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

var urlText = regexp.MustCompile(`https?://\S+`)

// keptMessage is a Git host's message as the project keeps and shows it:
// valid UTF-8, no URL carrying a query string or a fragment, and at most
// maxSyncError bytes, cut as Rails' truncate does (the last three are "...").
func keptMessage(message string) string {
	message = strings.ToValidUTF8(message, "�")
	message = urlText.ReplaceAllStringFunc(message, func(u string) string {
		// Punctuation that ends a sentence is not part of the URL.
		trimmed := strings.TrimRight(u, ":,.;)'\"")
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			return trimmed[:i] + u[len(trimmed):]
		}
		return u
	})
	if len(message) <= maxSyncError {
		return message
	}
	cut := maxSyncError - len("...")
	for cut > 0 && !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + "..."
}
