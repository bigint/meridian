// Package health polls a backend until it reports healthy.
package health

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Wait polls url every interval until it answers 2xx or 3xx, or timeout
// elapses. Redirects are not followed. Each attempt gets its own short
// timeout so a hanging backend cannot stall the loop. If ctx ends first, its
// error is returned; on timeout the error carries the last status or
// transport error.
func Wait(ctx context.Context, c *http.Client, url string, interval, timeout time.Duration) error {
	if c == nil {
		c = http.DefaultClient
	}
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	deadline := time.Now().Add(timeout)
	last := "no attempt made"
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("unhealthy after %s: %s", timeout, last)
		}
		last = attempt(ctx, &client, url, min(interval*5, remaining))
		if last == "" {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		wait := min(interval, max(time.Until(deadline), 0))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// attempt makes one request and returns "" on success or a description of
// the failure.
func attempt(ctx context.Context, c *http.Client, url string, limit time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := c.Do(req)
	if err != nil {
		return err.Error()
	}
	resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return ""
	}
	return fmt.Sprintf("status %d", resp.StatusCode)
}
