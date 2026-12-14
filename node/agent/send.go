package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/proto"
)

const (
	telemetryTimeout = 30 * time.Second
	backoffMin       = 1 * time.Second
	backoffMax       = 60 * time.Second
)

// errAborted is a batch given up as the agent stops; its rows are read again after a restart.
var errAborted = errors.New("aborted")

// refusedError is a batch Meridian will never take: its rows are dropped.
type refusedError struct {
	rows   int64
	reason string
}

func (e *refusedError) Error() string {
	return e.reason
}

type postAnswer struct {
	Status  int
	After   time.Duration
	Skipped int64
}

type sender struct {
	Meridian *proto.Meridian
	Endpoint *url.URL
	Machine  string
}

func newSender(config Config, server proto.Config) (*sender, error) {
	meridian := proto.NewMeridian(server, client.UserAgent(), telemetryTimeout)
	endpoint, err := meridian.URL(proto.TelemetryPath)
	if err != nil {
		return nil, err
	}
	return &sender{Meridian: meridian, Endpoint: endpoint, Machine: config.MachineID}, nil
}

// Send posts a batch until Meridian settles it, or abort ends, and gives the rows Meridian skipped.
// A taken batch moves its rows' positions before anything else happens. It fails with a
// *refusedError, or errAborted.
func (s *sender) Send(abort context.Context, table proto.Table, batch []queued, positions *positions, events *shipper) (int64, error) {
	rows := int64(len(batch))
	body, err := gzipRows(batch)
	if err != nil {
		return 0, &refusedError{rows: rows, reason: "cannot compress a batch: " + err.Error()}
	}
	id := batchID()
	failures := 0
	for {
		answer, err := s.post(abort, table, id, body)
		// A batch Meridian answered is settled, even as the agent stops.
		if err != nil && abort.Err() != nil {
			return 0, errAborted
		}
		var reason string
		var wait time.Duration
		switch {
		case err != nil:
			reason = "post telemetry: " + err.Error()
		case succeeded(answer.Status):
			advance(batch, positions)
			return answer.Skipped, nil
		case retries(answer.Status):
			reason = fmt.Sprintf("Meridian answered %d", answer.Status)
			wait = answer.After
		default:
			slog.Warn("telemetry: batch dropped", "table", table.String(), "rows", rows, "status", answer.Status)
			advance(batch, positions)
			return 0, &refusedError{rows: rows, reason: fmt.Sprintf("Meridian refused a batch: %d", answer.Status)}
		}
		if wait == 0 {
			wait = proto.Backoff(backoffMin, backoffMax, failures)
		}
		failures++
		events.retrying(table, reason)
		timer := time.NewTimer(wait)
		select {
		case <-abort.Done():
			timer.Stop()
			return 0, errAborted
		case <-timer.C:
		}
	}
}

func (s *sender) post(ctx context.Context, table proto.Table, id string, body []byte) (postAnswer, error) {
	target := *s.Endpoint
	query := target.Query()
	query.Add("table", table.String())
	target.RawQuery = query.Encode()
	request, err := s.Meridian.RequestTo(ctx, http.MethodPost, &target, bytes.NewReader(body))
	if err != nil {
		return postAnswer{}, err
	}
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("Content-Type", proto.NDJSONContentType)
	request.Header.Set(proto.BatchHeader, id)
	request.Header.Set(proto.MachineHeader, s.Machine)
	response, err := s.Meridian.Do(request)
	if err != nil {
		return postAnswer{}, err
	}
	response.Body.Close()
	answer := postAnswer{
		Status: response.StatusCode,
		After:  client.RetryAfter(response.Header.Get("Retry-After")),
	}
	if succeeded(answer.Status) {
		skipped, err := strconv.ParseUint(strings.TrimSpace(response.Header.Get(proto.SkippedHeader)), 10, 64)
		if err == nil {
			answer.Skipped = wireInt64(skipped)
		}
	}
	return answer, nil
}

// advance moves the positions of the rows that came from container lines past them.
func advance(batch []queued, positions *positions) {
	for _, row := range batch {
		if row.Position != nil {
			positions.Advance(row.Position.Container, row.Position.At)
		}
	}
}

func succeeded(status int) bool {
	return status >= 200 && status <= 299
}

// retries: busy, down or set up wrong all retry, as none is the rows' fault.
func retries(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return status >= 500 && status <= 599
}

func gzipRows(rows []queued) ([]byte, error) {
	var body bytes.Buffer
	encoder := gzip.NewWriter(&body)
	for _, row := range rows {
		if _, err := encoder.Write(row.Line); err != nil {
			return nil, err
		}
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// batchID is Meridian's dedup token: the same for every attempt of one batch.
func batchID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}
