package githost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v93/github"
)

const msgNotConnected = "GitHub isn't connected: set GITHUB_PAT in Settings → GitHub"

// tokenKey is the hold key for the token: GitHub counts requests per
// token's owner.
const tokenKey = "token"

// GitHub is the Host for GitHub, through one personal access token, as that
// token's owner. It is safe for concurrent use.
type GitHub struct {
	cfg     Config
	now     func() time.Time
	base    http.RoundTripper
	timeout time.Duration
	holds   *holds
	etags   *lru[etagAnswer]

	mu     sync.Mutex
	client *github.Client // made on first use, dropped by SetConfig
}

var _ Host = (*GitHub)(nil)

// NewGitHub returns a client for c. now is the clock holds are measured by.
func NewGitHub(c Config, now func() time.Time) *GitHub {
	return &GitHub{
		cfg:     c,
		now:     now,
		base:    newBaseTransport(),
		timeout: requestTimeout,
		holds:   &holds{until: map[string]time.Time{}},
		etags:   newLRU(etagCacheLimit, etagEntryLimit, func(a etagAnswer) int { return len(a.etag) + len(a.body) }),
	}
}

// api is the go-github client for the token.
func (g *GitHub) api() (*github.Client, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.client != nil {
		return g.client, nil
	}
	if g.cfg.Mode() == ModeNone {
		return nil, &Error{Message: msgNotConnected}
	}
	api, err := g.cfg.apiURL()
	if err != nil {
		return nil, &Error{Message: err.Error()}
	}
	base := api.String()
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	rt := &transport{base: g.base, key: tokenKey, holds: g.holds, etags: g.etags, now: g.now}
	c, err := github.NewClient(
		github.WithURLs(&base, nil),
		github.WithAuthToken(g.cfg.Token),
		github.WithHTTPClient(&http.Client{Transport: rt, Timeout: g.timeout, CheckRedirect: sameOrigin}),
	)
	if err != nil {
		return nil, &Error{Message: "GitHub client: " + err.Error()}
	}
	g.client = c
	return c, nil
}

// sameOrigin follows a redirect only to the scheme and host it came from. The
// token is added under the client, to every request it sends, so a redirect
// elsewhere would carry it there.
func sameOrigin(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if from := via[0].URL; req.URL.Scheme != from.Scheme || req.URL.Host != from.Host {
		return errors.New("refused a redirect to another host")
	}
	return nil
}

// start is the client and the owner and name for one call, with a context
// that leaves holds to the transport alone.
func (g *GitHub) start(ctx context.Context, repo Repo) (context.Context, *github.Client, string, string, error) {
	owner, name, ok := strings.Cut(repo.FullName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, nil, "", "", &Error{Message: fmt.Sprintf("%q isn't a repository's owner/name", repo.FullName)}
	}
	c, err := g.api()
	if err != nil {
		return nil, nil, "", "", err
	}
	return context.WithValue(ctx, github.BypassRateLimitCheck, true), c, owner, name, nil
}

func (g *GitHub) HeadSHA(ctx context.Context, repo Repo) (string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return "", err
	}
	// Repositories.GetBranch, as go-github's other reads do it. GetBranch
	// itself hands the request to the transport directly, past the
	// http.Client: no timeout, and an error answer loses GitHub's message.
	path := fmt.Sprintf("repos/%s/%s/branches/%s", owner, name, url.PathEscape(repo.Branch))
	req, err := c.NewRequest(cctx, http.MethodGet, path, nil)
	if err != nil {
		return "", &Error{Message: "GET " + path + ": " + err.Error()}
	}
	var branch github.Branch
	resp, err := c.Do(req, &branch)
	if err != nil {
		return "", fail(ctx, resp, err)
	}
	return branch.GetCommit().GetSHA(), nil
}

// Tarball streams the gzip tar of the repository at sha. GitHub answers the
// API call with a redirect to a pre-signed codeload URL. The API call carries
// the token; the redirect is not followed by the
// client, which would refuse another host, but fetched with a plain request
// that carries none. A host that never answers is cut off after
// downloadHeaderTimeout, but the body has no timeout of its own: a large
// repository takes longer than a request should, so callers bound the body
// read with ctx. The caller closes it. No error quotes the download URL: its
// query is a short-lived credential.
func (g *GitHub) Tarball(ctx context.Context, repo Repo, sha string) (io.ReadCloser, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("repos/%s/%s/tarball/%s", owner, name, url.PathEscape(sha))
	req, err := c.NewRequest(cctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, &Error{Message: "GET " + path + ": " + err.Error()}
	}
	api := c.Client()
	api.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := api.Do(req)
	if err != nil {
		return nil, fail(ctx, nil, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusOK {
		ghResp := &github.Response{Response: resp}
		return nil, unreadable(fail(ctx, ghResp, github.CheckResponse(resp)), ghResp)
	}
	if resp.StatusCode == http.StatusOK {
		return nil, &Error{Message: "GET " + path + ": GitHub answered without a redirect to the tarball"}
	}
	location, err := resp.Location()
	if err != nil {
		return nil, &Error{Message: "GET " + path + ": GitHub's redirect has no usable Location"}
	}
	dl, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
	if err != nil {
		return nil, &Error{Message: "GET " + path + ": " + err.Error()}
	}
	shown := location.Scheme + "://" + location.Host + location.Path // no query: it is the signature
	plain := &http.Client{Transport: g.downloadTransport()}          // no credentials, no overall timeout
	got, err := plain.Do(dl)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, &Error{Message: fmt.Sprintf("GET %s: %v", shown, err)}
	}
	if got.StatusCode != http.StatusOK {
		got.Body.Close()
		return nil, unreadable(&Error{Message: fmt.Sprintf("GET %s: %d", shown, got.StatusCode)}, &github.Response{Response: got})
	}
	return got.Body, nil
}

// downloadTransport is the base transport with a limit on how long the answer's
// headers take.
func (g *GitHub) downloadTransport() http.RoundTripper {
	if t, ok := g.base.(*http.Transport); ok {
		t = t.Clone()
		t.ResponseHeaderTimeout = downloadHeaderTimeout
		return t
	}
	return g.base
}

// Commits is the branch's latest commits, newest first.
func (g *GitHub) Commits(ctx context.Context, repo Repo, limit int) ([]Commit, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	list, resp, err := c.Repositories.ListCommits(cctx, owner, name, &github.CommitsListOptions{
		SHA: repo.Branch, ListOptions: github.ListOptions{PerPage: limit},
	})
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	commits := make([]Commit, 0, len(list))
	for _, rc := range list {
		commit := rc.GetCommit()
		// The committer date says when a commit landed on the branch, as the
		// API orders them. The author date says when it was written, which a
		// rebased or merged pull request carries over from days before.
		landed := commit.GetCommitter().GetDate()
		if landed.IsZero() {
			landed = commit.GetAuthor().GetDate()
		}
		commits = append(commits, Commit{
			SHA:         rc.GetSHA(),
			Author:      commit.GetAuthor().GetName(),
			CommittedAt: utc(landed),
			Message:     commit.GetMessage(),
		})
	}
	return commits, nil
}

// unreadable makes a 403 an ErrNotFound too: GitHub answers 403 for a
// repository the token was not granted, and 404 for one it can't see.
// A 403 for the rate limit never gets here: the transport turned it into a hold.
func unreadable(err error, resp *github.Response) error {
	var e *Error
	if errors.As(err, &e) && e.Kind == nil && resp != nil && resp.Response != nil &&
		(resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) {
		e.Kind = ErrNotFound
	}
	return err
}

// SetConfig switches to c, such as a token just saved in settings: later
// calls use it.
func (g *GitHub) SetConfig(c Config) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg, g.client = c, nil
}

// fail turns what a call returned into an *Error, or the caller's context
// error when it ended. GitHub echoes no credential, and neither do the
// requests' URLs, so the messages carry none.
func fail(ctx context.Context, resp *github.Response, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var held *heldError
	if errors.As(err, &held) {
		return rateLimitedError(held.retryAt)
	}
	if answer, message, ok := answered(err); ok {
		return answerError(answer, message)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return &Error{Message: fmt.Sprintf("%s %s: %v", strings.ToUpper(urlErr.Op), urlErr.URL, urlErr.Err)}
	}
	if resp != nil && resp.Request != nil {
		return &Error{Message: fmt.Sprintf("%s %s: %v", resp.Request.Method, resp.Request.URL.Redacted(), err)}
	}
	return &Error{Message: err.Error()}
}

// answered finds the answer behind an error GitHub sent, with its message.
func answered(err error) (*http.Response, string, bool) {
	if e, ok := errors.AsType[*github.ErrorResponse](err); ok && e.Response != nil {
		return e.Response, e.Message, true
	}
	if e, ok := errors.AsType[*github.RateLimitError](err); ok && e.Response != nil {
		return e.Response, e.Message, true
	}
	if e, ok := errors.AsType[*github.AbuseRateLimitError](err); ok && e.Response != nil {
		return e.Response, e.Message, true
	}
	if e, ok := errors.AsType[*github.RedirectionError](err); ok && e.Response != nil {
		return e.Response, "", true
	}
	return nil, "", false
}

// answerError is `<METHOD> <url>: <status> - <GitHub's message>`.
func answerError(resp *http.Response, message string) *Error {
	text := strconv.Itoa(resp.StatusCode)
	if req := resp.Request; req != nil {
		text = req.Method + " " + req.URL.Redacted() + ": " + text
	}
	if message != "" {
		text += " - " + message
	}
	e := &Error{Message: text}
	if resp.StatusCode == http.StatusNotFound {
		e.Kind = ErrNotFound
	}
	return e
}

func rateLimitedError(retryAt time.Time) *Error {
	return &Error{
		Message: fmt.Sprintf("GitHub's API rate limit is used up until %s UTC. Meridian asks again after that.", retryAt.UTC().Format("15:04")),
		Kind:    ErrRateLimited,
	}
}

func utc(t github.Timestamp) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}
