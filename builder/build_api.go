package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

const (
	apiRequestTimeout = 30 * time.Second
	// sourceTimeout: GitHub may take minutes for a big repository.
	sourceTimeout     = 10 * time.Minute
	apiMaxAnswerBytes = 1 << 20
)

// finishFor is a minute short of the build's quiet limit, so a restarting control plane still
// gets the result.
const finishFor = proto.BuilderQuietAfter - time.Minute

const (
	finishBackoff        = time.Second
	finishBackoffCeiling = 30 * time.Second
)

// errStopped is Meridian's answer to a log post or a result for a build it stopped: 409, the
// build was cancelled, replaced or already ended; 404, it is no longer this builder's.
var errStopped = errors.New("Meridian stopped the build")

// errRefused is any other 4xx to a log post: sending it again won't help.
var errRefused = errors.New("Meridian refused the log")

type API struct {
	Meridian *proto.Meridian
}

// Claim asks for a build: nil when there is none. running names the builds it is still running:
// any other it holds is let go.
func (a *API) Claim(ctx context.Context, running []uuid.UUID) (*proto.BuildJob, error) {
	body, err := json.Marshal(proto.ClaimRequest{Running: running})
	if err != nil {
		return nil, fmt.Errorf("encoding a claim: %w", err)
	}
	status, answer, err := a.post(ctx, proto.ClaimPath, body, "application/json")
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		var job proto.BuildJob
		if err := json.Unmarshal(answer, &job); err != nil {
			return nil, fmt.Errorf("POST %s: decoding the job: %w", proto.ClaimPath, err)
		}
		return &job, nil
	}
	return nil, proto.NewStatusError(http.MethodPost, proto.ClaimPath, status)
}

// Source is the build's source tarball. The download, body included, must end within
// sourceTimeout; the caller closes the body.
func (a *API) Source(ctx context.Context, id uuid.UUID) (*http.Response, error) {
	path := proto.SourcePath(id)
	ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
	request, err := a.Meridian.Request(ctx, http.MethodGet, path, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	response, err := a.Meridian.Do(request)
	if err != nil {
		cancel()
		return nil, proto.NewSendError(http.MethodGet, path, err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, proto.NewStatusError(http.MethodGet, path, response.StatusCode)
	}
	response.Body = &proto.CancelOnClose{ReadCloser: response.Body, Cancel: cancel}
	return response, nil
}

// AppendLog adds text to the build's log; errStopped when Meridian stopped the build. An empty
// post is the builder's heartbeat.
func (a *API) AppendLog(id uuid.UUID, text []byte) error {
	path := proto.LogPath(id)
	status, _, err := a.post(context.Background(), path, text, proto.LogContentType)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusConflict || status == http.StatusNotFound:
		return errStopped
	case success(status):
		return nil
	}
	err = proto.NewStatusError(http.MethodPost, path, status)
	if status >= 400 && status < 500 {
		return fmt.Errorf("%w: %w", errRefused, err)
	}
	return err
}

// Finish sends the build's result, trying again for up to within, or until stop is done;
// errStopped when Meridian stopped the build first. A repeat of a result Meridian recorded, whose
// first answer was lost, succeeds.
func (a *API) Finish(stop context.Context, id uuid.UUID, result proto.BuildResult, within time.Duration) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encoding the build's result: %w", err)
	}
	path := proto.FinishPath(id)
	giveUp := time.Now().Add(within)
	for failures := 0; ; failures++ {
		// Not stop: a result already on its way should still arrive.
		status, _, err := a.post(context.Background(), path, body, "application/json")
		if err == nil {
			switch {
			case status == http.StatusConflict || status == http.StatusNotFound:
				return errStopped
			case success(status):
				return nil
			case status >= 400 && status < 500:
				return proto.NewStatusError(http.MethodPost, path, status)
			}
			err = proto.NewStatusError(http.MethodPost, path, status)
		}
		if failures == 0 {
			slog.Warn(fmt.Sprintf("build %s: %s; trying again", id, err))
		}
		// A heartbeat, so the build isn't failed as quiet; its 409 can't tell a done build from a
		// cancelled one.
		a.AppendLog(id, nil)
		wait := proto.Backoff(finishBackoff, finishBackoffCeiling, failures)
		if time.Now().Add(wait).After(giveUp) {
			return err
		}
		select {
		case <-time.After(wait):
		case <-stop.Done():
			return err
		}
	}
}

// Prune asks Meridian which images to delete.
func (a *API) Prune(ctx context.Context, request proto.PruneRequest) (proto.PruneList, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return proto.PruneList{}, fmt.Errorf("encoding a prune request: %w", err)
	}
	status, answer, err := a.post(ctx, proto.PrunePath, body, "application/json")
	if err != nil {
		return proto.PruneList{}, err
	}
	if status != http.StatusOK {
		return proto.PruneList{}, proto.NewStatusError(http.MethodPost, proto.PrunePath, status)
	}
	var list proto.PruneList
	if err := json.Unmarshal(answer, &list); err != nil {
		return proto.PruneList{}, fmt.Errorf("POST %s: decoding the answer: %w", proto.PrunePath, err)
	}
	return list, nil
}

// Pruned tells Meridian which deployments' images are gone.
func (a *API) Pruned(ctx context.Context, pruned proto.Pruned) error {
	body, err := json.Marshal(pruned)
	if err != nil {
		return fmt.Errorf("encoding a prune request: %w", err)
	}
	status, _, err := a.post(ctx, proto.PrunedPath, body, "application/json")
	if err != nil {
		return err
	}
	if !success(status) {
		return proto.NewStatusError(http.MethodPost, proto.PrunedPath, status)
	}
	return nil
}

// post sends body to path and reads the answer, all within apiRequestTimeout: its status and body.
func (a *API) post(ctx context.Context, path string, body []byte, contentType string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, apiRequestTimeout)
	defer cancel()
	request, err := a.Meridian.Request(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Content-Type", contentType)
	response, err := a.Meridian.Do(request)
	if err != nil {
		return 0, nil, proto.NewSendError(http.MethodPost, path, err)
	}
	answer, err := proto.ReadBody(response, apiMaxAnswerBytes)
	if err != nil {
		return 0, nil, fmt.Errorf("POST %s: reading the answer: %w", path, err)
	}
	return response.StatusCode, answer, nil
}

func success(status int) bool {
	return status >= 200 && status < 300
}
