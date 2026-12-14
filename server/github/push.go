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
	Message *string
}

// onPush answers a push for each service that deploys the branch on push.
func (s *Handler) onPush(ctx context.Context, push push) {
	services, err := service.AutoDeploying(ctx, s.Store.Read())
	if err != nil {
		slog.Error("read the services a push moves", "error", err.Error())
		return
	}
	for _, svc := range services {
		repo, branch, ok := svc.Settings.Source.RepoBranch()
		if !ok || !strings.EqualFold(repo, push.Repo) || branch != push.Branch {
			continue
		}
		if err := s.answer(ctx, svc, push); err != nil {
			slog.Warn("answer a push", "service", svc.ID, "error", err.Error())
		}
	}
}

// answer: a push not from the last head seen may be out of order, so GitHub is asked for the
// branch's head.
func (s *Handler) answer(ctx context.Context, svc service.Service, push push) error {
	var sha, message string
	if svc.LastHead != nil && *svc.LastHead == push.Before {
		sha = push.After
		if push.Message != nil {
			message = *push.Message
		}
	} else {
		latest, err := s.Git.Head(ctx, push.Repo, push.Branch)
		if err != nil {
			return err
		}
		sha, message = latest.SHA, latest.Message
	}
	if sha == "" || (svc.LastHead != nil && *svc.LastHead == sha) {
		return nil
	}
	seen := head{SHA: sha, Wanted: !deploy.SkipCI(message) && s.watched(ctx, svc, sha)}
	if message != "" {
		seen.Message = &message
	}
	if err := s.consider(ctx, svc, seen); err != nil {
		return fmt.Errorf("push: %w", err)
	}
	return nil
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
	repo, _, ok := svc.Settings.Source.RepoBranch()
	if !ok {
		return true
	}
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
