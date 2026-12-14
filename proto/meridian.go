package proto

// The HTTPS client the node and the builder use to talk to Meridian.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	meridianURLEnv   = "MERIDIAN_URL"
	meridianTokenEnv = "MERIDIAN_TOKEN"

	meridianConnectTimeout = 30 * time.Second
	meridianKeepalive      = 30 * time.Second
	// Under the 10 s Meridian keeps an idle connection, so no request goes out on one it is closing.
	meridianIdleTimeout = 5 * time.Second
)

// Config is where Meridian is and the token to show it.
type Config struct {
	URL   *url.URL
	Token string
}

// String hides the token.
func (c Config) String() string {
	return fmt.Sprintf("{URL:%v Token:%s}", c.URL, redacted)
}

// Required is an environment variable that must be set and not empty.
func Required(name string) (string, error) {
	value, ok := EnvSet(name)
	if !ok {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

// ConfigFromEnv reads MERIDIAN_URL and MERIDIAN_TOKEN.
func ConfigFromEnv() (Config, error) {
	raw, err := Required(meridianURLEnv)
	if err != nil {
		return Config{}, err
	}
	parsed, err := url.Parse(raw)
	if err == nil && parsed.Host == "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		err = errors.New("empty host")
	}
	if err != nil {
		return Config{}, fmt.Errorf("MERIDIAN_URL %q is not a URL: %w", raw, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return Config{}, fmt.Errorf("MERIDIAN_URL %q must be http:// or https://", raw)
	}
	token, err := Required(meridianTokenEnv)
	if err != nil {
		return Config{}, err
	}
	return Config{URL: parsed, Token: token}, nil
}

// MeridianError is a call to Meridian that failed: Err when it could not be sent, else the failing
// Status Meridian answered with.
type MeridianError struct {
	Method string
	Path   string
	Status int
	Err    error
}

func (e *MeridianError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s %s: %v", e.Method, e.Path, e.Err)
	}
	return fmt.Sprintf("%s %s: status %d", e.Method, e.Path, e.Status)
}

func (e *MeridianError) Unwrap() error {
	return e.Err
}

// NewSendError is a request that could not be sent, or whose answer could not be read.
func NewSendError(method, path string, err error) *MeridianError {
	return &MeridianError{Method: method, Path: path, Err: err}
}

// NewStatusError is an answer with a failing status.
func NewStatusError(method, path string, status int) *MeridianError {
	return &MeridianError{Method: method, Path: path, Status: status}
}

// ReadBody is a response's body, cut to its first limit bytes. It closes the body.
func ReadBody(response *http.Response, limit int) ([]byte, error) {
	defer response.Body.Close()
	return io.ReadAll(io.LimitReader(response.Body, int64(limit)))
}

// Meridian is an HTTP client to Meridian that shows the token with every request.
type Meridian struct {
	client    *http.Client
	base      string
	token     string
	userAgent string
}

// NewMeridian never follows redirects: that would send the token elsewhere and turn a POST into a
// GET. A timeout of 0 means none.
func NewMeridian(config Config, userAgent string, timeout time.Duration) *Meridian {
	dialer := &net.Dialer{Timeout: meridianConnectTimeout, KeepAlive: meridianKeepalive}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: meridianConnectTimeout,
		IdleConnTimeout:     meridianIdleTimeout,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Meridian{
		client:    client,
		base:      strings.TrimRight(config.URL.String(), "/"),
		token:     config.Token,
		userAgent: userAgent,
	}
}

// String hides the token.
func (m *Meridian) String() string {
	return fmt.Sprintf("{base:%s}", m.base)
}

// URL is path on Meridian.
func (m *Meridian) URL(path string) (*url.URL, error) {
	joined := m.base + path
	parsed, err := url.Parse(joined)
	if err != nil {
		return nil, fmt.Errorf("%s is not a URL: %w", joined, err)
	}
	return parsed, nil
}

// Request is a request to path on Meridian, with the token and the user agent.
func (m *Meridian) Request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	target, err := m.URL(path)
	if err != nil {
		return nil, err
	}
	return m.RequestTo(ctx, method, target, body)
}

// RequestTo is a request to target, with the token and the user agent.
func (m *Meridian) RequestTo(ctx context.Context, method string, target *url.URL, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+m.token)
	request.Header.Set("User-Agent", m.userAgent)
	return request, nil
}

// Do sends a request made by Request or RequestTo.
func (m *Meridian) Do(request *http.Request) (*http.Response, error) {
	return m.client.Do(request)
}
