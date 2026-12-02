package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// Version is the kaji version, sent in the User-Agent. main sets it.
var Version = "dev"

// maxBody is the largest response body a node reads.
const maxBody = 8 << 20

type httpSource struct {
	base, token string
	client      *http.Client
}

// NewHTTPSource is a Source that talks to Meridian's /agent endpoints.
func NewHTTPSource(baseURL, token string, client *http.Client) Source {
	if client == nil {
		client = http.DefaultClient
	}
	return &httpSource{base: strings.TrimRight(baseURL, "/"), token: token, client: client}
}

func (s *httpSource) do(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("User-Agent", "kaji-node/"+Version)
	return s.client.Do(req)
}

func (s *httpSource) Desired(ctx context.Context, etag string) (nodeapi.Desired, bool, error) {
	var d nodeapi.Desired
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/agent/desired", nil)
	if err != nil {
		return d, false, err
	}
	if etag != "" {
		// The state holds the bare revision; the ETag is that revision quoted.
		if !strings.HasPrefix(etag, `"`) {
			etag = `"` + etag + `"`
		}
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.do(req)
	if err != nil {
		return d, false, fmt.Errorf("GET /agent/desired: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return d, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return d, false, fmt.Errorf("GET /agent/desired: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return d, false, fmt.Errorf("GET /agent/desired: read body: %w", err)
	}
	if len(body) > maxBody {
		return d, false, fmt.Errorf("GET /agent/desired: response over %d bytes", maxBody)
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nodeapi.Desired{}, false, fmt.Errorf("GET /agent/desired: decode: %w", err)
	}
	return d, true, nil
}

func (s *httpSource) Report(ctx context.Context, r nodeapi.Report) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/agent/reports", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.do(req)
	if err != nil {
		return fmt.Errorf("POST /agent/reports: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode == http.StatusTooManyRequests {
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs > 0 {
			return &RetryAfterError{After: time.Duration(secs) * time.Second}
		}
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return &RejectedError{Status: resp.StatusCode, Message: strings.TrimSpace(truncate(string(body), 200))}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("POST /agent/reports: status %d", resp.StatusCode)
	}
	return nil
}

// RejectedError is Meridian refusing a report as invalid: sending the same
// report again can never succeed, so the node drops it.
type RejectedError struct {
	Status  int
	Message string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("POST /agent/reports: status %d: %s", e.Status, e.Message)
}

// RetryAfterError is Meridian refusing a report for now (429), with how long
// to wait before sending another.
type RetryAfterError struct{ After time.Duration }

func (e *RetryAfterError) Error() string {
	return fmt.Sprintf("POST /agent/reports: status 429, retry after %s", e.After)
}
