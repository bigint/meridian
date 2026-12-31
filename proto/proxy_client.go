package proto

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
)

// ControlServerError is the proxy's own refusal: its message, and the status it came with.
type ControlServerError struct {
	Status  int
	Message string
}

func (e *ControlServerError) Error() string {
	return e.Message
}

// ControlSocket is where the calls below find the proxy: Socket, but in tests.
var ControlSocket = Socket

// controlHTTP talks to the proxy over its control socket, on a connection per call.
var controlHTTP = &http.Client{
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", ControlSocket)
		},
		DisableKeepAlives: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func ProxyDeploy(ctx context.Context, name string, req DeployRequest) error {
	_, err := controlCall(ctx, http.MethodPut, "/services/"+name, req)
	return err
}

func ProxyRemove(ctx context.Context, name string) error {
	_, err := controlCall(ctx, http.MethodDelete, "/services/"+name, nil)
	return err
}

func ProxyList(ctx context.Context) ([]Service, error) {
	answer, err := controlCall(ctx, http.MethodGet, "/services", nil)
	if err != nil {
		return nil, err
	}
	var services []Service
	if err := json.Unmarshal(answer, &services); err != nil {
		return nil, fmt.Errorf("decode answer: %w", err)
	}
	return services, nil
}

func ProxyInstance(ctx context.Context) (string, error) {
	answer, err := controlCall(ctx, http.MethodGet, "/instance", nil)
	if err != nil {
		return "", err
	}
	var instance string
	if err := json.Unmarshal(answer, &instance); err != nil {
		return "", fmt.Errorf("decode answer: %w", err)
	}
	return instance, nil
}

func ProxySetPeering(ctx context.Context, peering Peering) error {
	_, err := controlCall(ctx, http.MethodPut, "/peering", peering)
	return err
}

func ProxyCertificates(ctx context.Context) ([]CertRef, error) {
	answer, err := controlCall(ctx, http.MethodGet, "/certificates", nil)
	if err != nil {
		return nil, err
	}
	var held []CertRef
	if err := json.Unmarshal(answer, &held); err != nil {
		return nil, fmt.Errorf("decode answer: %w", err)
	}
	return held, nil
}

func ProxyPutCertificate(ctx context.Context, certificate Certificate) error {
	_, err := controlCall(ctx, http.MethodPut, "/certificates/"+url.PathEscape(certificate.Name), certificate)
	return err
}

func ProxyDropCertificate(ctx context.Context, name string) error {
	_, err := controlCall(ctx, http.MethodDelete, "/certificates/"+url.PathEscape(name), nil)
	return err
}

// controlCall sends one request to the proxy's control socket, and is the answer's body when it
// succeeded. A nil body sends none.
func controlCall(ctx context.Context, method, path string, body any) ([]byte, error) {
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

	response, err := controlHTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("proxy control socket %s: %w", ControlSocket, err)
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
