package main

// Deleting a tag frees no disk; the registry's garbage collector, on a timer, does that.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	pruneEvery = 10 * time.Minute
	pruneFirst = time.Minute
)

// prune deletes the tags of deployments Meridian no longer needs, and every tag of
// removed services.
func prune(ctx context.Context, api *API, registry *Registry) error {
	repositories, err := registry.Repositories(ctx, proto.MaxPruneRepositories)
	if err != nil {
		return fmt.Errorf("listing the registry: %w", err)
	}
	images, tags := 0, 0
	for {
		// Only the first request sends the repositories: gone services don't change between
		// batches.
		request := proto.PruneRequest{Repositories: repositories}
		repositories = nil
		list, err := api.Prune(ctx, request)
		if err != nil {
			return fmt.Errorf("asking Meridian what to prune: %w", err)
		}
		for _, repository := range list.DeadRepositories {
			tags += deleteRepository(ctx, registry, repository)
		}
		var gone proto.Pruned
		for _, image := range list.Images {
			if _, err := registry.DeleteTag(ctx, image.Repository, image.Tag); err != nil {
				slog.Warn(fmt.Sprintf("registry: deleting deployment %s's image: %s", image.Deployment, err))
				continue
			}
			gone.Deployments = append(gone.Deployments, image.Deployment)
		}
		if len(gone.Deployments) > 0 {
			if err := api.Pruned(ctx, gone); err != nil {
				return fmt.Errorf("asking Meridian what to prune: %w", err)
			}
		}
		images += len(gone.Deployments)
		// A short batch was the last; one where nothing went would come back the same.
		if len(list.Images) < proto.MaxPruneBatch || len(gone.Deployments) == 0 {
			break
		}
	}
	if images > 0 || tags > 0 {
		slog.Info(fmt.Sprintf("registry: let go of %d deployments' images and %d tags of removed services", images, tags))
	}
	return nil
}

// deleteRepository deletes every tag of repository: how many it deleted.
func deleteRepository(ctx context.Context, registry *Registry, repository string) int {
	tags, err := registry.Tags(ctx, repository)
	if err != nil {
		slog.Warn(fmt.Sprintf("registry: listing %s: %s", repository, err))
		return 0
	}
	deleted := 0
	for _, tag := range tags {
		found, err := registry.DeleteTag(ctx, repository, tag)
		if err != nil {
			slog.Warn(fmt.Sprintf("registry: deleting %s:%s: %s", repository, tag, err))
			continue
		}
		if found {
			deleted++
		}
	}
	return deleted
}
