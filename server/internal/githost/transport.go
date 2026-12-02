package githost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Timeouts for every request to GitHub. Variables so the tests can shorten them.
var (
	connectTimeout = 5 * time.Second
	requestTimeout = 20 * time.Second // the whole request, the answer's body included

	// downloadHeaderTimeout is how long a tarball download waits for the
	// answer's headers. The body has no timeout: a large repository takes as
	// long as it takes, and the caller's context bounds it.
	downloadHeaderTimeout = 30 * time.Second
)

// How long to send nothing after GitHub says too many requests: what it asks
// for, but at least the minute GitHub's guide advises when it doesn't say. The
// hourly limit resets within the hour, so longer is a bad header.
const (
	holdMin = time.Minute
	holdMax = time.Hour
)

// A 403 is a rate limit, not a refusal, when its message says so.
var rateLimitMessage = regexp.MustCompile(`(?i)rate limit exceeded|secondary rate limit|abuse`)

// errorBodyLimit bounds how much of a 403's body is read for its message.
const errorBodyLimit = 64 << 10

// newBaseTransport is the HTTP transport under every client: 5 seconds to
// connect.
func newBaseTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	return t
}

// heldError is the transport's refusal to send while a hold is in force, and
// its answer to a request GitHub refused for its rate limit.
type heldError struct{ retryAt time.Time }

func (e *heldError) Error() string {
	return "rate limited until " + e.retryAt.UTC().Format(time.RFC3339)
}

// holds remembers, per installation or token, until when nothing is sent.
// GitHub counts requests per App installation, or per token's owner, and may
// block an integration that keeps asking after it was told to stop.
type holds struct {
	mu    sync.Mutex
	until map[string]time.Time
}

// check is the end of the hold on key, if one is in force at now.
func (h *holds) check(key string, now time.Time) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	until, ok := h.until[key]
	if ok && !now.Before(until) {
		delete(h.until, key)
		return time.Time{}, false
	}
	return until, ok
}

// start holds key until the time the answer's headers give, and returns the
// end of the hold, which is never earlier than one already in force.
func (h *holds) start(key string, header http.Header, now time.Time) time.Time {
	until := now.Add(holdFor(header, now))
	h.mu.Lock()
	defer h.mu.Unlock()
	if current, ok := h.until[key]; ok && current.After(until) {
		return current
	}
	h.until[key] = until
	return until
}

// holdFor is retry-after when GitHub sends it; else, when the hour's requests
// are used up, until the hourly reset; then clamped to a minute and an hour.
// Every answer carries x-ratelimit-reset, but it is the hourly limit's: a
// secondary limit without retry-after waits the minute.
func holdFor(header http.Header, now time.Time) time.Duration {
	var wait time.Duration
	if after := strings.TrimSpace(header.Get("Retry-After")); after != "" {
		seconds, _ := strconv.Atoi(after)
		wait = time.Duration(seconds) * time.Second
	} else if header.Get("X-RateLimit-Remaining") == "0" {
		reset, _ := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64)
		wait = time.Unix(reset, 0).Sub(now)
	}
	return min(max(wait, holdMin), holdMax)
}

// etagAnswer is a 200 answer kept for its ETag.
type etagAnswer struct {
	etag   string
	header http.Header
	body   []byte
}

// transport is the one HTTP transport under authentication for one
// installation, or for the token. On every GET it sends the last answer's
// ETag as If-None-Match and turns a 304 into the remembered 200; a 304 costs
// no rate limit. Before every request it refuses, without sending, while a
// hold is in force for its key, and after every answer it starts one when
// GitHub said to stop.
type transport struct {
	base  http.RoundTripper
	key   string // whose limit: "token" or "installation <id>"
	holds *holds
	etags *lru[etagAnswer]
	now   func() time.Time
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if until, held := t.holds.check(t.key, t.now()); held {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, &heldError{retryAt: until}
	}

	cacheKey := t.key + " " + req.URL.String()
	var cached *etagAnswer
	if req.Method == http.MethodGet {
		if answer, ok := t.etags.get(cacheKey); ok {
			cached = &answer
			req = req.Clone(req.Context())
			req.Header.Set("If-None-Match", answer.etag)
		}
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	if refused, limited := t.rateLimited(resp); limited {
		retryAt := t.holds.start(t.key, resp.Header, t.now())
		if refused {
			io.Copy(io.Discard, io.LimitReader(resp.Body, errorBodyLimit))
			resp.Body.Close()
			return nil, &heldError{retryAt: retryAt}
		}
	}

	switch {
	case resp.StatusCode == http.StatusNotModified && cached != nil:
		resp.Body.Close()
		return cached.response(req, resp), nil
	case req.Method == http.MethodGet && resp.StatusCode == http.StatusOK && resp.Header.Get("ETag") != "":
		t.remember(cacheKey, resp)
	}
	return resp, nil
}

// rateLimited says whether GitHub said to stop: refused when the answer is a
// refusal for the rate limit (a 429, or a 403 for it), limited too when the
// answer worked but used the hour's last request.
func (t *transport) rateLimited(resp *http.Response) (refused, limited bool) {
	exhausted := resp.Header.Get("X-RateLimit-Remaining") == "0"
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true, true
	case http.StatusForbidden:
		if exhausted || rateLimitMessage.MatchString(peekMessage(resp)) {
			return true, true
		}
	}
	return false, exhausted
}

// peekMessage is the message of a JSON error answer, leaving the body to be
// read again.
func peekMessage(resp *http.Response) string {
	head, err := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
	resp.Body = readCloser{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
	if err != nil {
		return ""
	}
	var body struct {
		Message string `json:"message"`
	}
	json.Unmarshal(head, &body)
	return body.Message
}

// remember keeps a 200 answer for its ETag when it is small enough, leaving
// the body to be read again either way.
func (t *transport) remember(cacheKey string, resp *http.Response) {
	head, err := io.ReadAll(io.LimitReader(resp.Body, int64(etagEntryLimit)+1))
	if err != nil || len(head) > etagEntryLimit {
		resp.Body = readCloser{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
		return
	}
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(head))
	t.etags.add(cacheKey, etagAnswer{etag: resp.Header.Get("ETag"), header: resp.Header.Clone(), body: head})
}

// response is the remembered 200 as the answer to req, with the rate-limit
// headers of the 304 that confirmed it.
func (a *etagAnswer) response(req *http.Request, notModified *http.Response) *http.Response {
	header := a.header.Clone()
	for key, values := range notModified.Header {
		if strings.HasPrefix(key, "X-Ratelimit-") {
			header[key] = values
		}
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", http.StatusOK, http.StatusText(http.StatusOK)),
		StatusCode:    http.StatusOK,
		Proto:         notModified.Proto,
		ProtoMajor:    notModified.ProtoMajor,
		ProtoMinor:    notModified.ProtoMinor,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(a.body)),
		ContentLength: int64(len(a.body)),
		Request:       req,
	}
}

type readCloser struct {
	io.Reader
	io.Closer
}
