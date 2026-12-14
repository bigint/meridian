package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"time"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	tickTimeout = 30 * time.Second
	postTimeout = 15 * time.Second
)

// busyError is Meridian answering 429: try again after After.
type busyError struct {
	After time.Duration
}

func (e *busyError) Error() string {
	return fmt.Sprintf("post snapshot: Meridian answered 429 Too Many Requests (retry after %s)", e.After)
}

type reporter struct {
	Config   Config
	Docker   *docker.Engine
	Meridian *proto.Meridian
	Endpoint *url.URL
	Shipper  *shipper
}

func newReporter(config Config, server proto.Config, engine *docker.Engine, shipper *shipper) (*reporter, error) {
	meridian := proto.NewMeridian(server, client.UserAgent(), postTimeout)
	endpoint, err := meridian.URL(proto.SnapshotsPath)
	if err != nil {
		return nil, err
	}
	return &reporter{
		Config:   config,
		Docker:   engine,
		Meridian: meridian,
		Endpoint: endpoint,
		Shipper:  shipper,
	}, nil
}

func (r *reporter) Run(ctx context.Context) {
	var failures uint32
	for {
		tick, cancel := context.WithTimeout(ctx, tickTimeout)
		err := r.Tick(tick)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil && errors.Is(tick.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("no snapshot within %s", tickTimeout)
		}
		if err == nil {
			if failures > 0 {
				slog.Info("snapshot delivered", "after_failures", failures)
			}
			failures = 0
		} else {
			if failures < ^uint32(0) {
				failures++
			}
			slog.Warn("snapshot failed", "error", err.Error(), "consecutive_failures", failures)
		}
		wait := time.NewTimer(delayAfter(err, failures))
		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case <-wait.C:
		}
	}
}

func (r *reporter) Tick(ctx context.Context) error {
	health := r.Shipper.Health()
	body, err := takeSnapshot(ctx, r.Docker, r.Config, proto.Version(), health)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	return r.Post(ctx, body)
}

func (r *reporter) Post(ctx context.Context, body []byte) error {
	request, err := r.Meridian.RequestTo(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("post snapshot: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := r.Meridian.Do(request)
	if err != nil {
		return fmt.Errorf("post snapshot: %w", err)
	}
	status := response.StatusCode
	after := client.RetryAfter(response.Header.Get("Retry-After"))
	if status == http.StatusTooManyRequests {
		response.Body.Close()
		return &busyError{After: after}
	}
	if status < 200 || status > 299 {
		reason := client.RefusalReason(client.ReadAnswer(response))
		if reason != "" {
			return fmt.Errorf("post snapshot: Meridian answered %s: %s", client.Status(status), reason)
		}
		return fmt.Errorf("post snapshot: Meridian answered %s", client.Status(status))
	}
	response.Body.Close()
	return nil
}

// delayAfter backs off; after a 429, waits `Retry-After` plus up to 20%, so a fleet told the same wait
// doesn't return at once.
func delayAfter(err error, failures uint32) time.Duration {
	delay := proto.Backoff(proto.Interval, client.MaxBackoff, int(failures))
	var busy *busyError
	if errors.As(err, &busy) {
		after := time.Duration(float64(busy.After) * (1 + 0.2*rand.Float64()))
		return max(delay, min(after, client.MaxBackoff))
	}
	return delay
}
