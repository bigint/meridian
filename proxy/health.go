package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

const healthInterval = 1 * time.Second

// probeTimeout: so a backend that accepts and never answers can't stall the loop.
const probeTimeout = 5 * time.Second

// Probe is a health check: a GET of URL, or a connect to Addr when URL is empty.
type Probe struct {
	// An app with no health path is healthy once it listens, whatever it answers.
	Addr string
	URL  string
	// Sent as a request for the service's host: apps like Django refuse one for the target's
	// address.
	Host string
}

// HealthClient follows no redirects (any 3xx is healthy) and keeps no idle pool, which would
// never be reaped.
type HealthClient struct {
	client *http.Client
}

func newHealthClient() *HealthClient {
	dialer := &net.Dialer{}
	transport := &http.Transport{
		Proxy:              nil,
		DialContext:        dialer.DialContext,
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	return &HealthClient{client: &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// check is nil when the probe passed, or why it failed. It gives the probe at most limit.
func (c *HealthClient) check(ctx context.Context, probe Probe, limit time.Duration) error {
	limit = min(limit, probeTimeout)
	tried, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if probe.URL == "" {
		var dialer net.Dialer
		conn, err := dialer.DialContext(tried, "tcp", probe.Addr)
		if err != nil {
			if ctx.Err() == nil && errors.Is(tried.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("no connection within %s", limit)
			}
			return err
		}
		conn.Close()
		return nil
	}
	request, err := http.NewRequestWithContext(tried, http.MethodGet, probe.URL, nil)
	if err != nil {
		return err
	}
	request.Host = probe.Host
	// Send no User-Agent: net/http would add its own.
	request.Header["User-Agent"] = []string{""}
	response, err := c.client.Do(request)
	if err != nil {
		if ctx.Err() == nil && errors.Is(tried.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("no answer within %s", limit)
		}
		return err
	}
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 400 {
		return fmt.Errorf("status %d", response.StatusCode)
	}
	return nil
}

// HealthError is a probe that never passed within its timeout, with the last reason it failed.
type HealthError struct {
	Timeout time.Duration
	Last    string
}

func (e *HealthError) Error() string {
	return fmt.Sprintf("unhealthy after %s: %s", e.Timeout, e.Last)
}

// waitHealthy checks probe every healthInterval until it passes, giving each check at most
// probeTimeout, and no more than is left. It is a *HealthError when the probe never passed, or
// ctx's error when ctx ended first.
func waitHealthy(ctx context.Context, client *HealthClient, probe Probe, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	remaining := func() time.Duration { return max(time.Until(deadline), 0) }

	last := "no attempt made"
	for {
		left := remaining()
		if left == 0 {
			return &HealthError{Timeout: timeout, Last: last}
		}
		err := client.check(ctx, probe, left)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		last = err.Error()
		pause := time.NewTimer(min(healthInterval, remaining()))
		select {
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return ctx.Err()
		}
	}
}
