package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/bigint/meridian/torii/internal/router"
)

// Client talks to a Torii control socket.
type Client struct {
	http *http.Client
}

// Dial returns a client for the unix socket at socket. It connects lazily.
func Dial(socket string) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}}
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://torii"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("torii control socket: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return fmt.Errorf("%s", e.Error)
		}
		return fmt.Errorf("torii: %s %s: %s", method, path, resp.Status)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// Deploy health-checks r.Target and switches name to it.
func (c *Client) Deploy(ctx context.Context, name string, r DeployRequest) error {
	return c.do(ctx, http.MethodPut, "/services/"+url.PathEscape(name), r, nil)
}

// Remove deletes the service and waits for its in-flight requests to drain.
func (c *Client) Remove(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/services/"+url.PathEscape(name), nil, nil)
}

// List returns the routed services.
func (c *Client) List(ctx context.Context) ([]router.Service, error) {
	var out []router.Service
	if err := c.do(ctx, http.MethodGet, "/services", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetRemote replaces the remote routes: host to the other nodes' Torii
// addresses that serve it.
func (c *Client) SetRemote(ctx context.Context, routes map[string][]string) error {
	return c.do(ctx, http.MethodPut, "/remote", routes, nil)
}

// Remote returns the remote routes.
func (c *Client) Remote(ctx context.Context) (map[string][]string, error) {
	var out map[string][]string
	if err := c.do(ctx, http.MethodGet, "/remote", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}
