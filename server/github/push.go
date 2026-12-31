package github

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/service"
)

// push is a branch GitHub said moved.
type push struct {
	Repo    string
	Branch  string
	Before  string
	After   string
	Message string
}

// maxLooks bounds how often one answer starts over because the service moved under it.
const maxLooks = 5

// onPush answers a push for each service that deploys the branch on push. The error is of those
// it couldn't answer: the others aren't answered again for the same push.
func (s *Handler) onPush(ctx context.Context, push push) error {
	services, err := service.AutoDeploying(ctx, s.Store.Read())
	if err != nil {
		return fmt.Errorf("read the services a push moves: %w", err)
	}
	var failed []error
	for _, svc := range services {
		err := s.answer(ctx, svc, push)
		if errors.Is(err, githost.ErrNotFound) {
			// The repository or the branch is gone, or the App may no longer read it.
			slog.Warn("answer a push", "service", svc.ID, "error", err.Error())
			continue
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("service %s: %w", svc.ID, err))
		}
	}
	return errors.Join(failed...)
}

// answer: a push not from the last head seen may be out of order, so GitHub is asked for the
// branch's head. It starts over when another head was recorded while it asked.
func (s *Handler) answer(ctx context.Context, svc service.Service, push push) error {
	for range maxLooks {
		repo, branch, ok := svc.Settings.Source.RepoBranch()
		if !ok || !strings.EqualFold(repo, push.Repo) || branch != push.Branch {
			return nil
		}
		seen, err := s.look(ctx, svc, push)
		if err != nil {
			return err
		}
		if seen == nil {
			return nil
		}
		moved, err := s.consider(ctx, svc, *seen)
		if err != nil {
			return fmt.Errorf("push: %w", err)
		}
		if !moved {
			return nil
		}
		again, err := service.Get(ctx, s.Store.Read(), svc.ID)
		if err != nil {
			return fmt.Errorf("push: %w", err)
		}
		if again == nil {
			return nil
		}
		svc = *again
	}
	return errors.New("push: the service kept changing")
}

// look is the head the push brings the service, nil when it was seen before.
func (s *Handler) look(ctx context.Context, svc service.Service, push push) (*head, error) {
	var sha, message string
	if svc.LastHead != nil && *svc.LastHead == push.Before {
		sha, message = push.After, push.Message
	} else {
		latest, err := s.Git.Head(ctx, push.Repo, push.Branch)
		if err != nil {
			return nil, err
		}
		sha, message = latest.SHA, latest.Message
	}
	if sha == "" || (svc.LastHead != nil && *svc.LastHead == sha) {
		return nil, nil
	}
	seen := &head{SHA: sha, Wanted: !deploy.SkipCI(message) && s.watched(ctx, svc, sha)}
	if message != "" {
		seen.Message = &message
	}
	return seen, nil
}

// watched says whether the push to sha changed a file the service watches. When GitHub can't
// say, a push that may matter deploys.
func (s *Handler) watched(ctx context.Context, svc service.Service, sha string) bool {
	patterns := svc.Settings.WatchPatterns()
	if svc.LastHead == nil {
		return true
	}
	last := *svc.LastHead
	if len(patterns) == 0 || svc.AutoDeployPausedAt != nil {
		return true
	}
	repo, _, _ := svc.Settings.Source.RepoBranch()
	files, err := s.Git.ChangedFiles(ctx, repo, last, sha)
	if errors.Is(err, githost.ErrTooManyFiles) {
		return true
	}
	if err != nil {
		slog.Warn("read the files a push changed", "service", svc.ID, "error", err.Error())
		return true
	}
	watched := service.Watches(patterns, files)
	if !watched {
		slog.Info("a push changed no file the service watches: it doesn't deploy",
			"service", svc.ID, "sha", sha)
	}
	return watched
}
