package proto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
)

// ControlServerError is the proxy's own refusal: its message, and the status it came with.
type ControlServerError struct {
	Status  int
	Message string
}

func (e *ControlServerError) Error() string {
	return e.Message
}

// ControlClient talks to the proxy over its control socket, Socket.
type ControlClient struct{}

func (c ControlClient) Deploy(ctx context.Context, name string, req DeployRequest) error {
	_, err := c.call(ctx, http.MethodPut, "/services/"+name, req)
	return err
}

func (c ControlClient) Remove(ctx context.Context, name string) error {
	_, err := c.call(ctx, http.MethodDelete, "/services/"+name, nil)
	return err
}

func (c ControlClient) List(ctx context.Context) ([]Service, error) {
	answer, err := c.call(ctx, http.MethodGet, "/services", nil)
	if err != nil {
		return nil, err
	}
	var services []Service
	if err := json.Unmarshal(answer, &services); err != nil {
		return nil, fmt.Errorf("decode answer: %w", err)
	}
	return services, nil
}

func (c ControlClient) Instance(ctx context.Context) (string, error) {
	answer, err := c.call(ctx, http.MethodGet, "/instance", nil)
	if err != nil {
		return "", err
	}
	var instance string
	if err := json.Unmarshal(answer, &instance); err != nil {
		return "", fmt.Errorf("decode answer: %w", err)
	}
	return instance, nil
}

func (c ControlClient) SetPeering(ctx context.Context, peering Peering) error {
	_, err := c.call(ctx, http.MethodPut, "/peering", peering)
	return err
}

// call sends one request on a connection of its own, and is the answer's body when it succeeded.
// A nil body sends none.
func (c ControlClient) call(ctx context.Context, method, path string, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		payload = encoded
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://meridian-proxy"+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Close = true

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", Socket)
	if err != nil {
		return nil, fmt.Errorf("proxy control socket %s: %w", Socket, err)
	}
	defer conn.Close()
	// A cancelled ctx ends the call: the connection closes under it.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	if err := request.Write(conn); err != nil {
		return nil, fmt.Errorf("proxy control socket: %w", err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), request)
	if err != nil {
		return nil, fmt.Errorf("proxy control socket: %w", err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("proxy control socket: %w", err)
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return answer, nil
	}
	var refusal ErrorBody
	if json.Unmarshal(answer, &refusal) == nil && refusal.Error != "" {
		return nil, &ControlServerError{Status: response.StatusCode, Message: refusal.Error}
	}
	return nil, fmt.Errorf("%s %s: %d %s", method, path, response.StatusCode, http.StatusText(response.StatusCode))
}
