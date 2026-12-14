package github

import (
	"context"
	"fmt"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// headError wraps a store or deploy error of recording a head.
func headError(err error) error {
	return fmt.Errorf("record a head: %w", err)
}

// head is a branch's newest commit, and whether it should deploy.
type head struct {
	SHA     string
	Message *string
	Wanted  bool
}

// consider records the head seen for a service, and queues its deploy when it is wanted and the
// service deploys on push. It reads the service again in the write transaction: GitHub was
// slow, and a pause or newer head may have landed.
func (s *Handler) consider(ctx context.Context, seenBy service.Service, seen head) error {
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return headError(err)
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, seenBy.ID)
	if err != nil {
		return headError(err)
	}
	if svc == nil {
		return nil
	}
	source, was := svc.Settings.Source, seenBy.Settings.Source
	if source.Kind != was.Kind || !source.SameBranch(was) || !proto.SamePtr(svc.LastHead, seenBy.LastHead) {
		return nil
	}
	if !svc.Settings.AutoDeploy || svc.AutoDeployPausedAt != nil || !seen.Wanted {
		if err := service.SetHead(ctx, tx, svc.ID, seen.SHA, now); err != nil {
			return headError(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return headError(err)
		}
		return nil
	}
	sha := seen.SHA
	request := deploy.Request{
		ServiceID: svc.ID,
		Kind:      deploy.KindPush,
		SHA:       &sha,
		Message:   seen.Message,
	}
	d, err := deploy.QueueTx(ctx, tx, s.Vault, request, now)
	if err != nil {
		return headError(err)
	}
	target, err := audit.Service(ctx, tx, svc.ID)
	if err != nil {
		return headError(err)
	}
	details := map[string]any{"sha": seen.SHA, "deployment": d.ID}
	if err := audit.Record(ctx, tx, audit.Actor{Label: "GitHub"}, "service.deploy_push", target, details); err != nil {
		return headError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return headError(err)
	}
	s.Live.Publish(s.World.ServiceTopics(svc.ID))
	return nil
}
