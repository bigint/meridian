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

	"github.com/bigint/meridian/proto"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const socket = "/var/run/docker.sock"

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

// Engine is a handle on Docker, shared by everyone who calls it.
type Engine struct {
	docker *client.Client
	// What each Engine made from this one starts from.
	transport *http.Transport
}

// Connect settles on a shared API version: daemons refuse one above their own, and new ones any
// below 1.44.
func Connect(ctx context.Context) (*Engine, error) {
	return ConnectAt(ctx, socket)
}

// ConnectAt is Connect to a Docker that listens at another socket.
func ConnectAt(ctx context.Context, socket string) (*Engine, error) {
	transport := &http.Transport{
		MaxIdleConns:          6,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    true,
		ResponseHeaderTimeout: callTimeout,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	docker, err := newClient(transport, "")
	if err != nil {
		return nil, fmt.Errorf("connect to Docker at unix://%s: %w", socket, err)
	}
	_, err = docker.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	if err != nil {
		return nil, fmt.Errorf("connect to Docker at unix://%s: %w", socket, err)
	}
	return &Engine{docker: docker, transport: transport}, nil
}

// WithTimeout is the same Docker, with calls that wait at most timeout for an answer, its status
// and headers; what follows, such as a stream of logs, is not bounded. 0 waits as long as it
// takes.
func (e *Engine) WithTimeout(timeout time.Duration) *Engine {
	transport := e.transport.Clone()
	transport.ResponseHeaderTimeout = timeout
	docker, err := newClient(transport, e.docker.ClientVersion())
	if err != nil {
		// Only an API version that doesn't parse fails, and this one is what Docker settled on.
		panic(err)
	}
	return &Engine{docker: docker, transport: transport}
}

// An empty version is settled with Docker on the first call.
func newClient(transport *http.Transport, version string) (*client.Client, error) {
	calls := &http.Client{Transport: transport, CheckRedirect: client.CheckRedirect}
	return client.New(client.WithHTTPClient(calls), client.WithAPIVersion(version))
}

// CPUs is fewer than the host's in an LXC or under a CPU set; 0 when Docker doesn't say.
func (e *Engine) CPUs(ctx context.Context) (int64, error) {
	info, err := e.docker.Info(ctx, client.InfoOptions{})
	if err != nil {
		return 0, api("info", err)
	}
	return int64(info.Info.NCPU), nil
}

// Memory is the host's, in bytes; 0 when Docker doesn't say.
func (e *Engine) Memory(ctx context.Context) (int64, error) {
	info, err := e.docker.Info(ctx, client.InfoOptions{})
	if err != nil {
		return 0, api("info", err)
	}
	return info.Info.MemTotal, nil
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
		var raw container.StatsResponse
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
		if IsNotFound(err) {
			return nil, nil
		}
		return nil, api(action, err)
	}
	defer stream.Body.Close()
	var raw container.StatsResponse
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

// Short is the first 12 characters of an id, as Docker shows it.
func Short(id string) string {
	return proto.Cut(id, 12)
}
