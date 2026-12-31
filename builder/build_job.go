package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/bigint/meridian/proto"
)

const buildTimeout = 60 * time.Minute

// finishWhileStopping is within the 30 s the installer gives meridian-builder to stop.
const finishWhileStopping = 20 * time.Second

var errTimedOut = fmt.Errorf("the build took longer than %d minutes", int(buildTimeout/time.Minute))

// runJob builds job and sends Meridian its result. shutdown is the builder stopping.
func runJob(shutdown context.Context, api *API, registry *Registry, config *Config, job proto.BuildJob) error {
	id := job.ID
	slog.Info(fmt.Sprintf("build %s: %s at %s as %s", id, job.Repo, job.Commit, job.Image))
	// Cancelled on stop, or when a log post gets 409 or 404.
	cancelled, cancel := context.WithCancel(shutdown)
	defer cancel()
	cancelledByMeridian := func() bool {
		return cancelled.Err() != nil && shutdown.Err() == nil
	}
	log, shipped := startLog(shutdown, api, id, cancel)

	deadline, stopDeadline := context.WithTimeoutCause(cancelled, buildTimeout, errTimedOut)
	digest, built := buildImage(deadline, api, registry, config, job, log)
	if built != nil && errors.Is(context.Cause(deadline), errTimedOut) {
		built = errTimedOut
	}
	stopDeadline()
	if built != nil && !cancelledByMeridian() {
		log.Line("Build failed: " + built.Error())
	}
	ended := time.Now()
	log.Close()
	<-shipped

	if cancelledByMeridian() {
		slog.Info(fmt.Sprintf("build %s: cancelled", id))
		return nil
	}
	var result proto.BuildResult
	switch {
	// Say so, or the deployment stays building.
	case shutdown.Err() != nil:
		result = proto.BuildResultFailed("meridian-builder stopped before the build finished")
	case built == nil:
		result = proto.BuildResultPushed(digest)
	default:
		result = proto.BuildResultFailed(proto.Cut(built.Error(), proto.MaxErrorBytes))
	}
	if result.Pushed != nil {
		slog.Info(fmt.Sprintf("build %s: pushed %s@%s", id, job.Image, result.Pushed.Digest))
	} else {
		slog.Warn(fmt.Sprintf("build %s: failed: %s", id, result.Failed.Error))
	}
	// The log's end took some of the time the result has.
	stop, within := shutdown, finishFor-time.Since(ended)
	if shutdown.Err() != nil {
		stop, within = context.Background(), finishWhileStopping
	}
	err := api.Finish(stop, id, result, within)
	if errors.Is(err, errStopped) {
		slog.Info(fmt.Sprintf("build %s: Meridian had stopped it before its result arrived", id))
		return nil
	}
	return err
}

// buildImage fetches the source, runs the plan's steps and pushes the image, in a work directory
// removed after: the pushed digest.
func buildImage(ctx context.Context, api *API, registry *Registry, config *Config, job proto.BuildJob, log *BuildLog) (string, error) {
	work, err := os.MkdirTemp("", fmt.Sprintf("meridian-build-%s-", job.ID))
	if err != nil {
		return "", fmt.Errorf("making the build's directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			slog.Warn(fmt.Sprintf("removing %s: %s", work, err))
		}
	}()

	log.Line(fmt.Sprintf("Fetching %s at %s", job.Repo, job.Commit))
	if err := fetchSource(ctx, api, job.ID, sourceDir(work)); err != nil {
		return "", err
	}
	steps, err := planSteps(work, job)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(planDir(work), 0o777); err != nil {
		return "", fmt.Errorf("making the build's directory: %w", err)
	}
	for _, step := range steps {
		log.Line("$ " + step.String())
		if err := runStep(ctx, step, work, config.BuildkitHost, log); err != nil {
			return "", err
		}
	}
	digest, err := pushImage(ctx, imageDir(work), job.Image, registry, config.RegistryLock, log)
	if err != nil {
		return "", fmt.Errorf("pushing the image: %w", err)
	}
	return digest, nil
}
