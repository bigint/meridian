package githost

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

const connectTimeout = 5 * time.Second
const requestTimeout = 20 * time.Second

// The body has no timeout: a large repository takes as long as it takes.
const downloadHeaderTimeout = 30 * time.Second
const maxRedirects = 10

var (
	errTooManyRedirects = fmt.Errorf("stopped after %d redirects", maxRedirects)
	// Credentials go with every API request, so a redirect elsewhere would carry them.
	errOtherHost = errors.New("refused a redirect to another host")
)

type clients struct {
	// Redirects only to the same origin.
	api *http.Client
	// Its redirect is a pre-signed download URL, fetched without credentials.
	apiNoRedirect *http.Client
	// No credentials and no overall timeout.
	download *http.Client
	// GitHub requires a User-Agent.
	userAgent string
}

func newClients() clients {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: connectTimeout}).DialContext
	return clients{
		api: &http.Client{
			Transport:     transport,
			Timeout:       requestTimeout,
			CheckRedirect: sameOriginOnly,
		},
		apiNoRedirect: &http.Client{
			Transport: transport,
			Timeout:   requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		download:  &http.Client{Transport: transport},
		userAgent: "meridian-server/" + proto.Version(),
	}
}

func sameOriginOnly(request *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if len(via) >= maxRedirects {
		return errTooManyRedirects
	}
	if !sameOrigin(request.URL, via[0].URL) {
		return errOtherHost
	}
	return nil
}

type reply struct {
	status  int
	headers http.Header
	body    []byte
}

// The message GitHub's error body carries, or "".
func message(body []byte) string {
	var said struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &said); err != nil {
		return ""
	}
	return said.Message
}

// The link a `Link` header names `rel="next"`.
func nextPage(link string) (*url.URL, bool) {
	for part := range strings.SplitSeq(link, ",") {
		target, params, found := strings.Cut(part, ";")
		if !found {
			continue
		}
		next := false
		for param := range strings.SplitSeq(params, ";") {
			if strings.TrimSpace(param) == `rel="next"` {
				next = true
			}
		}
		if !next {
			continue
		}
		target = strings.TrimRight(strings.TrimLeft(strings.TrimSpace(target), "<"), ">")
		parsed, err := url.Parse(target)
		if err != nil || !parsed.IsAbs() {
			continue
		}
		return parsed, true
	}
	return nil, false
}

// The error without the URL it was for.
func withoutURL(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func unanswered(method string, u *url.URL, err error) *Error {
	return newError(fmt.Sprintf("%s %s: %s", method, u, withoutURL(err)))
}

func refused(method string, u *url.URL, answer reply) *Error {
	text := fmt.Sprintf("%s %s: %d", method, u, answer.status)
	if said := message(answer.body); said != "" {
		text = fmt.Sprintf("%s - %s", text, said)
	}
	refusal := newError(text)
	switch answer.status {
	case http.StatusNotFound:
		refusal.reason = ErrNotFound
	case http.StatusUnauthorized:
		refusal.reason = ErrUnauthorized
	}
	return refusal
}

// Sends the request and reads the whole answer.
func answer(client *http.Client, request *http.Request) (reply, error) {
	response, err := client.Do(request)
	if err != nil {
		return reply{}, unanswered(request.Method, request.URL, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return reply{}, unanswered(request.Method, request.URL, err)
	}
	return reply{status: response.StatusCode, headers: response.Header, body: body}, nil
}

func (g *GitHub) request(ctx context.Context, method string, u *url.URL, bearer string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, unanswered(method, u, err)
	}
	request.Header.Set("User-Agent", g.clients.userAgent)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("Authorization", "Bearer "+bearer)
	return request, nil
}

func (g *GitHub) send(ctx context.Context, client *http.Client, u *url.URL, who sender) (reply, error) {
	bearer, err := g.bearer(ctx, who)
	if err != nil {
		return reply{}, err
	}
	request, err := g.request(ctx, http.MethodGet, u, bearer, nil)
	if err != nil {
		return reply{}, err
	}
	return answer(client, request)
}

// Sends as the App, with its JWT; body is nil to send none. The answer is nil when it has no body,
// such as a 204.
func changeJSON[T any](ctx context.Context, g *GitHub, method string, u *url.URL, jwt string, body any) (*T, error) {
	var sent io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, newError(fmt.Sprintf("%s %s: %s", method, u, err))
		}
		sent = bytes.NewReader(encoded)
	}
	request, err := g.request(ctx, method, u, jwt, sent)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	got, err := answer(g.clients.api, request)
	if err != nil {
		return nil, err
	}
	if got.status < 200 || got.status > 299 {
		return nil, unreadable(refused(method, u, got), got.status)
	}
	if len(got.body) == 0 {
		return nil, nil
	}
	var value T
	if err := json.Unmarshal(got.body, &value); err != nil {
		return nil, newError(fmt.Sprintf("%s %s: %s", method, u, err))
	}
	return &value, nil
}

// The answer, and its `Link` header ("" when none).
func getJSON[T any](ctx context.Context, g *GitHub, u *url.URL, who sender) (T, string, error) {
	var value T
	got, err := g.send(ctx, g.clients.api, u, who)
	if err != nil {
		return value, "", err
	}
	if got.status < 200 || got.status > 299 {
		return value, "", refused(http.MethodGet, u, got)
	}
	if err := json.Unmarshal(got.body, &value); err != nil {
		return value, "", newError(fmt.Sprintf("GET %s: %s", u, err))
	}
	return value, got.headers.Get("Link"), nil
}

// Tarball fetches a commit's source as a gzipped tarball; the caller reads and closes the body. No
// error quotes the download URL's query: it is a short-lived credential.
func (g *GitHub) Tarball(ctx context.Context, repo string, sha string) (*http.Response, error) {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return nil, err
	}
	u := endpoint("repos", owner, name, "tarball", sha)
	got, err := g.send(ctx, g.clients.apiNoRedirect, u, asOwner(owner))
	if err != nil {
		return nil, err
	}
	switch got.status {
	case http.StatusFound:
	case http.StatusOK:
		return nil, newError(fmt.Sprintf("GET %s: GitHub answered without a redirect to the tarball", u))
	default:
		return nil, unreadable(refused(http.MethodGet, u, got), got.status)
	}
	location, err := u.Parse(got.headers.Get("Location"))
	if got.headers.Get("Location") == "" || err != nil {
		return nil, newError(fmt.Sprintf("GET %s: GitHub's redirect has no usable Location", u))
	}
	shown := *location
	shown.RawQuery = ""
	shown.ForceQuery = false
	shown.Fragment = ""
	shown.RawFragment = ""

	// Only the answer's headers have a deadline; the body stays open until it is closed.
	downloadCtx, cancel := context.WithCancel(ctx)
	request, err := http.NewRequestWithContext(downloadCtx, http.MethodGet, location.String(), nil)
	if err != nil {
		cancel()
		return nil, newError(fmt.Sprintf("GET %s: %s", &shown, withoutURL(err)))
	}
	request.Header.Set("User-Agent", g.clients.userAgent)
	timer := time.AfterFunc(downloadHeaderTimeout, cancel)
	response, err := g.clients.download.Do(request)
	inTime := timer.Stop()
	if err != nil {
		cancel()
		if !inTime {
			return nil, newError(fmt.Sprintf("GET %s: no answer within %d seconds", &shown, int(downloadHeaderTimeout.Seconds())))
		}
		return nil, newError(fmt.Sprintf("GET %s: %s", &shown, withoutURL(err)))
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, unreadable(newError(fmt.Sprintf("GET %s: %d", &shown, response.StatusCode)), response.StatusCode)
	}
	response.Body = cancelOnClose{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

// Ends the download's context once its body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// GitHub answers 403 for a repository the App wasn't granted.
func unreadable(err *Error, status int) *Error {
	if err.reason == nil && (status == http.StatusForbidden || status == http.StatusNotFound) {
		err.reason = ErrNotFound
	}
	return err
}
