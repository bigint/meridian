package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

type agent struct {
	cfg    config
	docker *dockerClient
	hub    *statsHub // stats streams, shared by the live sampler and collection
	http   *http.Client
	log    *slog.Logger
	rand   func() float64 // in [0, 1)
	// collect is nil with MERIDIAN_LOGS off: then the agent never collects.
	collect *collection
}

// run sends a snapshot immediately, then once per jittered interval, backing
// off exponentially while sends fail. It returns when ctx is cancelled.
func (a *agent) run(ctx context.Context) {
	failures := 0
	for {
		err := a.tick(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			a.log.Warn("snapshot failed", "error", err, "consecutive_failures", failures)
		} else {
			if failures > 0 {
				a.log.Info("snapshot delivered", "after_failures", failures)
			}
			failures = 0
		}

		if sleepCtx(ctx, a.delayAfter(err, failures)) != nil {
			return
		}
	}
}

// delayAfter is how long to wait before the next snapshot: the jittered
// interval, doubled per failure, and after a 429 never sooner than Meridian's
// Retry-After (jittered up to 20% later, so a fleet told the same wait does
// not come back at once).
func (a *agent) delayAfter(err error, failures int) time.Duration {
	delay := nextDelay(a.cfg.interval, failures, a.rand())
	var busy *retryAfterError
	if errors.As(err, &busy) {
		delay = max(delay, min(time.Duration(float64(busy.after)*(1+0.2*a.rand())), maxBackoff))
	}
	return delay
}

func (a *agent) tick(parent context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("recovered from panic: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, tickTimeout)
	defer cancel()

	body, err := a.snapshotBody(ctx)
	if err != nil {
		return err
	}
	collect, err := postSnapshot(ctx, a.http, a.cfg.url+postPath, a.cfg.token, body)
	if err == nil && a.collect != nil {
		a.collect.set(collect)
	}
	return err
}

func (a *agent) snapshotBody(ctx context.Context) ([]byte, error) {
	containers, err := collectContainers(ctx, a.docker)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	snap := snapshot{
		AgentVersion:    version,
		MachineID:       a.cfg.machineID,
		Hostname:        a.cfg.hostname,
		IntervalSeconds: intervalSeconds(a.cfg.interval),
		Labels:          a.cfg.labels,
		Containers:      containers,
	}
	if a.collect != nil && a.collect.collecting() {
		snap.Collect = a.collect.sh.health()
	}
	body, truncated, err := encodeCapped(snap, maxPayload)
	if err != nil {
		return nil, err
	}
	if truncated {
		a.log.Warn("snapshot truncated to fit payload cap", "limit_bytes", maxPayload, "containers_total", len(containers))
	}
	return body, nil
}

// newSnapshotClient bounds the whole POST. Like the live line's client, it
// does not follow redirects: net/http would resend the Authorization header
// to the same host over plain http, and turn the POST into a GET on a 301 or
// 302. A redirect is reported as the unexpected status it is.
func newSnapshotClient(pin string) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = pinnedTLS(pin)
	return &http.Client{
		Transport:     t,
		Timeout:       postTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// postSnapshot sends one snapshot and reports whether Meridian's answer asks
// the agent to collect: a 2xx whose body is {"collect": true}. An empty body,
// as older Meridians send, means no.
func postSnapshot(ctx context.Context, client *http.Client, endpoint, token string, body []byte) (collect bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "meridian-agent/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("post snapshot: %w", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusTooManyRequests {
		return false, &retryAfterError{status: resp.Status, after: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, fmt.Errorf("post snapshot: unexpected status %s", resp.Status)
	}
	return collectAnswer(answer), nil
}

// collectAnswer reads {"collect": bool} from a snapshot's answer. No body, or
// one that is not that object, is false.
func collectAnswer(body []byte) bool {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return false
	}
	var a struct {
		Collect bool `json:"collect"`
	}
	if json.Unmarshal(body, &a) != nil {
		return false
	}
	return a.Collect
}

// retryAfterError is a 429, with how long Meridian asked the agent to wait
// (0 when it did not say).
type retryAfterError struct {
	status string
	after  time.Duration
}

func (e *retryAfterError) Error() string {
	return fmt.Sprintf("post snapshot: unexpected status %s (retry after %s)", e.status, e.after)
}

// parseRetryAfter reads a Retry-After header: delay-seconds or an HTTP date.
// Anything else, or a time already past, is 0.
func parseRetryAfter(v string, now time.Time) time.Duration {
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(min(max(secs, 0), int(maxBackoff/time.Second))) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil && at.After(now) {
		return min(at.Sub(now), maxBackoff)
	}
	return 0
}

// intervalSeconds is the snapshot interval as Meridian is told it: whole
// seconds, at least 1.
func intervalSeconds(d time.Duration) int {
	return max(int(d.Round(time.Second)/time.Second), 1)
}

// nextDelay is interval doubled per consecutive failure, jittered by ±20%
// from r in [0, 1). After a failure it is never more than maxBackoff; with
// none it is the interval as configured, however long.
func nextDelay(interval time.Duration, failures int, r float64) time.Duration {
	if failures == 0 {
		return jittered(interval, r)
	}
	return min(jittered(doubled(interval, maxBackoff, failures), r), maxBackoff)
}

// doubled is d doubled n times, but no more than ceiling. Both backoffs use
// it: the snapshot loop's and the live line's.
func doubled(d, ceiling time.Duration, n int) time.Duration {
	for i := 0; i < n && d < ceiling; i++ {
		d *= 2
	}
	return min(d, ceiling)
}

// jittered scales d by a factor in [0.8, 1.2) from r in [0, 1).
func jittered(d time.Duration, r float64) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*r))
}

// sleepCtx waits for d, or returns ctx's error if it ends first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
