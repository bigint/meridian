package sync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// maxSyncError is the most bytes of GitHub's message the project keeps.
const maxSyncError = 500

// failedSync is what the project keeps when a sync fails for a reason that is
// not GitHub's. The error itself, which may name more
// than a page should show, goes to the log.
const failedSync = "Meridian couldn't finish syncing; see the server log."

// keepFailureFor bounds writing failedSync, which runs after the sync's own
// context may have ended.
const keepFailureFor = 5 * time.Second

// SyncNow is what the scheduler runs: the repository, then the deploy
// workflow's runs, then PollBuilds, which reads a nodes project's source
// repos. When GitHub fails, the project keeps why, and its page and
// the board say so, and SyncNow succeeds: the next try is 30 seconds away, and
// a failed run every 30 seconds would bury the ones worth reading. Any other
// error is returned; unless it is the sync being cancelled, the project keeps
// failedSync too, so its page doesn't look fine while every sync fails.
func (s *Syncer) SyncNow(ctx context.Context, projectID int64, force bool) error {
	changed, err := s.Sync(ctx, projectID, force)
	if changed {
		s.changed()
	}
	if err == nil {
		err = s.PollWorkflowRuns(ctx, projectID)
	}
	// A source repo Meridian can't read is the app's problem, not the
	// project's: PollBuilds fails only when Meridian itself does.
	if err == nil && s.PollBuilds != nil {
		err = s.PollBuilds(ctx, projectID)
	}
	if err == nil {
		return s.reachedGitHost(ctx, projectID)
	}
	if failure, ok := errors.AsType[*githost.Error](err); ok {
		return s.missedGitHost(ctx, projectID, failure)
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	// The hold running out ends ctx too: write past it, briefly.
	keepCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keepFailureFor)
	defer cancel()
	if _, keepErr := s.keepSyncError(keepCtx, projectID, failedSync); keepErr != nil {
		return errors.Join(err, fmt.Errorf("sync: keep the failure of project %d: %w", projectID, keepErr))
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
	repo, err := s.keepSyncError(ctx, projectID, message)
	if err != nil {
		return fmt.Errorf("sync: keep the error of project %d: %w", projectID, err)
	}
	if repo != "" {
		s.log().Warn("the Git host failed", "repository", repo, "message", message)
	}
	return nil
}

// keepSyncError writes message as the project's sync_error, unless it is
// already. It returns the project's repository when it wrote, and "" when
// it didn't or the project is gone.
func (s *Syncer) keepSyncError(ctx context.Context, projectID int64, message string) (string, error) {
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
		if err := q.RecordSyncError(ctx, db.RecordSyncErrorParams{SyncError: sql.NullString{String: message, Valid: true}, ID: projectID}); err != nil {
			return err
		}
		repo = project.RepoFullName
		return nil
	})
	if err != nil {
		return "", err
	}
	return repo, nil
}

func (s *Syncer) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

var urlText = regexp.MustCompile(`(?i)https?://\S+`)

// keptMessage is a Git host's message as the project keeps and shows it:
// valid UTF-8, no URL carrying credentials (user:password@), a query string
// or a fragment, and at most maxSyncError bytes, cut at a character
// (the last three are "...").
func keptMessage(message string) string {
	message = strings.ToValidUTF8(message, "�")
	message = urlText.ReplaceAllStringFunc(message, func(u string) string {
		// Punctuation that ends a sentence is not part of the URL.
		trimmed := strings.TrimRight(u, ":,.;)'\"")
		end := u[len(trimmed):]
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		scheme, rest, _ := strings.Cut(trimmed, "://")
		authority, path, slash := strings.Cut(rest, "/")
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			authority = authority[i+1:]
		}
		if slash {
			path = "/" + path
		}
		return scheme + "://" + authority + path + end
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

func (s *Syncer) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}
