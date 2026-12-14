// Package docker is the node's and the agent's one way to Docker.
package docker

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
	"unicode/utf8"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

const Socket = "/var/run/docker.sock"

// A pull's stream isn't bounded by it, only the wait for its first answer.
const callTimeout = 120 * time.Second

// api is a call Docker refused, or one that never reached Docker.
func api(action string, err error) error {
	return fmt.Errorf("%s: %w", action, err)
}

// IsNotFound is Docker answering 404: the container, or what was asked of it, is gone.
func IsNotFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}

// Docker answered 404.
func notFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}

// Docker answered 409.
func conflict(err error) bool {
	return cerrdefs.IsConflict(err)
}

// Engine is a handle on Docker, shared by everyone who calls it.
type Engine struct {
	docker *client.Client
	// Shared by every Engine made from this one, whatever its timeout.
	transport *http.Transport
}

// Connect settles on a shared API version: daemons refuse one above their own, and new ones any
// below 1.44.
func Connect(ctx context.Context) (*Engine, error) {
	transport := &http.Transport{
		MaxIdleConns:       6,
		IdleConnTimeout:    30 * time.Second,
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", Socket)
		},
	}
	docker, err := newClient(transport, callTimeout, "")
	if err != nil {
		return nil, fmt.Errorf("connect to Docker at unix://%s: %w", Socket, err)
	}
	_, err = docker.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	if err != nil {
		return nil, fmt.Errorf("connect to Docker at unix://%s: %w", Socket, err)
	}
	return &Engine{docker: docker, transport: transport}, nil
}

// WithTimeout is the same Docker, with calls that wait at most timeout for an answer; for a
// stream, for its start. 0 waits as long as it takes.
func (e *Engine) WithTimeout(timeout time.Duration) *Engine {
	docker, err := newClient(e.transport, timeout, e.docker.ClientVersion())
	if err != nil {
		// Only an API version that doesn't parse fails, and this one is what Docker settled on.
		panic(err)
	}
	return &Engine{docker: docker, transport: e.transport}
}

// An empty version is settled with Docker on the first call.
func newClient(transport *http.Transport, timeout time.Duration, version string) (*client.Client, error) {
	calls := &http.Client{
		Transport:     &answerWithin{base: transport, after: timeout},
		CheckRedirect: client.CheckRedirect,
	}
	return client.New(client.WithHTTPClient(calls), client.WithAPIVersion(version))
}

// answerWithin bounds the wait for Docker's answer, its status and headers. What follows it, such
// as a stream of logs, is not bounded.
type answerWithin struct {
	base  http.RoundTripper
	after time.Duration
}

func (a *answerWithin) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.after <= 0 {
		return a.base.RoundTrip(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(a.after, cancel)
	resp, err := a.base.RoundTrip(req.WithContext(ctx))
	if !timer.Stop() {
		if err == nil {
			resp.Body.Close()
		}
		cancel()
		return nil, fmt.Errorf("no answer within %s: %w", a.after, context.DeadlineExceeded)
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelOnClose keeps a request's context until its answer is read.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// CPUs is fewer than the host's in an LXC or under a CPU set; 0 when Docker doesn't say.
func (e *Engine) CPUs(ctx context.Context) (int64, error) {
	info, err := e.docker.Info(ctx, client.InfoOptions{})
	if err != nil {
		return 0, api("info", err)
	}
	return max(int64(info.Info.NCPU), 0), nil
}

// Stats calls sample with each of the container's samples as Docker sends them. It returns nil
// once the container stops or ctx ends.
func (e *Engine) Stats(ctx context.Context, id string, sample func(Counters)) error {
	action := "stats " + Short(id)
	stream, err := e.docker.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return api(action, err)
	}
	defer stream.Body.Close()
	samples := jsontext.NewDecoder(stream.Body)
	for {
		var raw statsSample
		err := json.UnmarshalDecode(samples, &raw)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return api(action, err)
		}
		if counters, ok := countersOf(raw); ok {
			sample(counters)
		}
	}
}

// StatsOnce skips the second Docker would wait for a stream's first rates; nil for a container
// gone or stopped.
func (e *Engine) StatsOnce(ctx context.Context, id string) (*Counters, error) {
	action := "stats " + Short(id)
	stream, err := e.docker.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: false})
	if err != nil {
		if notFound(err) {
			return nil, nil
		}
		return nil, api(action, err)
	}
	defer stream.Body.Close()
	var raw statsSample
	err = json.UnmarshalDecode(jsontext.NewDecoder(stream.Body), &raw)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, api(action, err)
	}
	counters, ok := countersOf(raw)
	if !ok {
		return nil, nil
	}
	return &counters, nil
}

// Logs reads the container's logs. Docker is asked only when the first line is wanted; the
// stream lasts until ctx ends or the reader is closed.
func (e *Engine) Logs(ctx context.Context, id string, follow bool, from LogsFrom) *LogReader {
	return openLogs(ctx, e.docker, id, follow, from)
}

// Short is the first 12 characters of an id, as Docker shows it.
func Short(id string) string {
	if len(id) <= 12 || !utf8.RuneStart(id[12]) {
		return id
	}
	return id[:12]
}
