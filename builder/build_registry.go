package main

// The registry has no auth: only the builder's host reaches it, on loopback.

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	registryConnectTimeout = 10 * time.Second
	registryRequestTimeout = 60 * time.Second
	registryMaxAnswerBytes = 4 << 20
	registryMaxReasonBytes = 300
)

// Registry is the builder's own registry, through its HTTP API at /v2/.
type Registry struct {
	Client    *http.Client
	Base      *url.URL
	UserAgent string
}

func addressError(address string) error {
	return fmt.Errorf("%q isn't a registry address", address)
}

// newRegistry ignores proxies in the environment: the registry is on loopback.
func newRegistry(address, userAgent string) (*Registry, error) {
	base, err := url.Parse("http://" + address + "/v2/")
	if err != nil || base.Host == "" {
		return nil, addressError(address)
	}
	dialer := &net.Dialer{Timeout: registryConnectTimeout}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: dialer.DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Registry{Client: client, Base: base, UserAgent: userAgent}, nil
}

// URL is path under the registry's /v2/.
func (r *Registry) URL(path string) (*url.URL, error) {
	target, err := r.Base.Parse(path)
	if err != nil {
		return nil, addressError(r.Base.String() + path)
	}
	return target, nil
}

// Send sends a request with no body, which must end, its answer read, within
// registryRequestTimeout.
func (r *Registry) Send(ctx context.Context, method string, target *url.URL) (*http.Response, error) {
	return r.Do(ctx, method, target, registryRequestTimeout, nil, "", -1)
}

// Do sends a request that must end, its answer read, within timeout; the caller closes the body.
// A length of -1 leaves it to the body.
func (r *Registry) Do(ctx context.Context, method string, target *url.URL, timeout time.Duration, body io.Reader, contentType string, length int64) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s %s: %w", method, target, err)
	}
	request.Header.Set("User-Agent", r.UserAgent)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if length >= 0 {
		request.ContentLength = length
		if length == 0 {
			request.Body = http.NoBody
		}
	}
	response, err := r.Client.Do(request)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s %s: %w", method, target, err)
	}
	response.Body = &proto.CancelOnClose{ReadCloser: response.Body, Cancel: cancel}
	return response, nil
}

// GetJSON reads target into v: false when the registry has no such thing.
func (r *Registry) GetJSON(ctx context.Context, target *url.URL, v any) (bool, error) {
	response, err := r.Send(ctx, http.MethodGet, target)
	if err != nil {
		return false, err
	}
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		response.Body.Close()
		return false, nil
	default:
		return false, statusError(http.MethodGet, target, response)
	}
	body, err := proto.ReadBody(response, registryMaxAnswerBytes)
	if err != nil {
		return false, fmt.Errorf("%s %s: reading the answer: %w", http.MethodGet, target, err)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return false, fmt.Errorf("%s: the answer isn't what the registry API sends: %w", target, err)
	}
	return true, nil
}

// statusError is an answer with an unexpected status, with the start of its body as the reason.
// It closes the body.
func statusError(method string, target *url.URL, response *http.Response) error {
	body, _ := proto.ReadBody(response, registryMaxReasonBytes)
	reason := strings.TrimSpace(strings.ToValidUTF8(string(body), "�"))
	return fmt.Errorf("%s %s: %s: %s", method, target, response.Status, reason)
}
