package githost

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v93/github"
)

// filesPerQuery is how many files one GraphQL request reads (FilesAt). Each
// is one node: a request costs a single point of the GraphQL limit.
const filesPerQuery = 100

const (
	msgNotConnected   = "GitHub isn't connected: set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, or GITHUB_TOKEN"
	msgBadKey         = "GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App"
	msgBadAppID       = "GITHUB_APP_ID isn't a number: use the App ID from the App's settings page"
	msgNoInstallation = "This project has no GitHub App installation ID: edit the project and add it"
	msgHalfApp        = "The GitHub App needs both GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY: only one is set"
)

// GitHub is the Host for GitHub, through a GitHub App installation, so
// Meridian only ever has the access the App was granted, or through one
// personal access token, as that token's owner. It is safe for concurrent use.
type GitHub struct {
	cfg     Config
	now     func() time.Time
	base    http.RoundTripper
	timeout time.Duration
	holds   *holds
	etags   *lru[etagAnswer]
	blobs   *lru[string]

	mu      sync.Mutex
	clients map[string]*github.Client // by hold key: one per installation, or one for the token
	appID   int64
	key     *rsa.PrivateKey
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
		blobs:   newLRU(blobCacheLimit, 0, func(s string) int { return len(s) }),
		clients: map[string]*github.Client{},
	}
}

// client is the go-github client for repo's installation, or for the token.
func (g *GitHub) client(repo Repo) (*github.Client, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	mode := g.cfg.Mode()
	if mode == ModeNone {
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

	if mode == ModeApp {
		if err := g.parseApp(); err != nil {
			return nil, err
		}
		if repo.InstallationID == 0 {
			return nil, &Error{Message: msgNoInstallation}
		}
	}
	key := holdKey(mode, repo)
	if c, ok := g.clients[key]; ok {
		return c, nil
	}

	var rt http.RoundTripper = &transport{base: g.base, key: key, holds: g.holds, etags: g.etags, now: g.now}
	opts := []github.ClientOptionsFunc{github.WithURLs(&base, nil)}
	if mode == ModeApp {
		apps := ghinstallation.NewAppsTransportFromPrivateKey(rt, g.appID, g.key)
		apps.BaseURL = base
		rt = ghinstallation.NewFromAppsTransport(apps, repo.InstallationID)
	} else {
		opts = append(opts, github.WithAuthToken(g.cfg.Token))
	}
	opts = append(opts, github.WithHTTPClient(&http.Client{Transport: rt, Timeout: g.timeout, CheckRedirect: sameOrigin}))
	c, err := github.NewClient(opts...)
	if err != nil {
		return nil, &Error{Message: "GitHub client: " + err.Error()}
	}
	g.clients[key] = c
	return c, nil
}

// holdKey is whose rate limit, and whose access, a call to repo uses: its
// installation's, or the token's.
func holdKey(mode Mode, repo Repo) string {
	if mode == ModeApp {
		return "installation " + strconv.FormatInt(repo.InstallationID, 10)
	}
	return "token"
}

// sameOrigin follows a redirect only to the scheme and host it came from. The
// installation token is added under the client, to every request it sends,
// so a redirect elsewhere would carry it there.
func sameOrigin(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if from := via[0].URL; req.URL.Scheme != from.Scheme || req.URL.Host != from.Host {
		return errors.New("refused a redirect to another host")
	}
	return nil
}

// parseApp reads the App's ID and private key, once. Callers hold g.mu.
func (g *GitHub) parseApp() error {
	if g.key != nil {
		return nil
	}
	id, key, err := g.cfg.app()
	if err != nil {
		return err
	}
	g.appID, g.key = id, key
	return nil
}

// app is the App's ID and private key, read from the settings.
func (c Config) app() (int64, *rsa.PrivateKey, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.AppID), 10, 64)
	if err != nil || id <= 0 {
		return 0, nil, &Error{Message: msgBadAppID}
	}
	key, err := parseRSAKey(c.PrivateKey)
	if err != nil {
		return 0, nil, &Error{Message: msgBadKey}
	}
	return id, key, nil
}

// CheckApp says why the GitHub App settings can't be used when either is set:
// one is set without the other, the ID isn't a number, or the key isn't an
// RSA private key. nil when neither is set, or both work. Its message quotes
// neither.
func (c Config) CheckApp() error {
	if c.AppID == "" && c.PrivateKey == "" {
		return nil
	}
	if c.AppID == "" || c.PrivateKey == "" {
		return &Error{Message: msgHalfApp}
	}
	_, _, err := c.app()
	return err
}

// parseRSAKey reads a PEM RSA private key, PKCS#1 as GitHub gives it, or
// PKCS#8. Its errors never quote the key.
func parseRSAKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("not a private key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	return key, nil
}

// start is the client and the owner and name for one call, with a context
// that leaves holds to the transport alone.
func (g *GitHub) start(ctx context.Context, repo Repo) (context.Context, *github.Client, string, string, error) {
	owner, name, ok := strings.Cut(repo.FullName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, nil, "", "", &Error{Message: fmt.Sprintf("%q isn't a repository's owner/name", repo.FullName)}
	}
	c, err := g.client(repo)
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

func (g *GitHub) WorkflowRuns(ctx context.Context, repo Repo) ([]WorkflowRun, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	list, resp, err := c.Actions.ListRepositoryWorkflowRuns(cctx, owner, name, &github.ListWorkflowRunsOptions{
		Branch: repo.Branch, ListOptions: github.ListOptions{PerPage: 20},
	})
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	runs := make([]WorkflowRun, 0, len(list.WorkflowRuns))
	for _, r := range list.WorkflowRuns {
		runs = append(runs, WorkflowRun{
			ID:           r.GetID(),
			Path:         r.GetPath(),
			HeadSHA:      r.GetHeadSHA(),
			HeadBranch:   r.GetHeadBranch(),
			Event:        r.GetEvent(),
			Status:       r.GetStatus(),
			Conclusion:   r.GetConclusion(),
			DisplayTitle: r.GetDisplayTitle(),
			HTMLURL:      r.GetHTMLURL(),
			RunStartedAt: utc(r.GetRunStartedAt()),
			UpdatedAt:    utc(r.GetUpdatedAt()),
		})
	}
	return runs, nil
}

// DefaultBranch is the branch GitHub serves a repository's code from. A 403
// or 404 is ErrNotFound: the installation can't read the repository.
func (g *GitHub) DefaultBranch(ctx context.Context, repo Repo) (string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return "", err
	}
	r, resp, err := c.Repositories.Get(cctx, owner, name)
	if err != nil {
		return "", unreadable(fail(ctx, resp, err), resp)
	}
	return r.GetDefaultBranch(), nil
}

// Tarball streams the gzip tar of the repository at sha. GitHub answers the
// API call with a redirect to a pre-signed codeload URL. The API call carries
// the installation's credentials; the redirect is not followed by the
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

// unreadable makes a 403 an ErrNotFound too: GitHub answers 403 for a
// repository the installation was not granted, and 404 for one it can't see.
// A 403 for the rate limit never gets here: the transport turned it into a hold.
func unreadable(err error, resp *github.Response) error {
	var e *Error
	if errors.As(err, &e) && e.Kind == nil && resp != nil && resp.Response != nil &&
		(resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) {
		e.Kind = ErrNotFound
	}
	return err
}

// Tree is every file at the commit. GitHub cuts a very large tree short and
// says so; read as whole, it would look as if the missing configs were deleted.
func (g *GitHub) Tree(ctx context.Context, repo Repo, sha string) ([]Entry, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	tree, resp, err := c.Git.GetTree(cctx, owner, name, sha, true)
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	if tree.GetTruncated() {
		return nil, &Error{Message: fmt.Sprintf("GitHub truncated the tree of %s: the repository has too many files to read", sha[:min(7, len(sha))])}
	}
	var entries []Entry
	for _, e := range tree.Entries {
		if e.GetType() == "blob" {
			entries = append(entries, Entry{Path: e.GetPath(), SHA: e.GetSHA()})
		}
	}
	return entries, nil
}

// Blob is a file's content by its SHA. A blob read once costs no request, to
// the same installation or token: another may not be allowed to read it.
func (g *GitHub) Blob(ctx context.Context, repo Repo, sha string) (string, error) {
	cacheKey := holdKey(g.config().Mode(), repo) + " " + strings.ToLower(repo.FullName) + " " + sha
	if content, ok := g.blobs.get(cacheKey); ok {
		return content, nil
	}
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return "", err
	}
	blob, resp, err := c.Git.GetBlob(cctx, owner, name, sha)
	if err != nil {
		return "", fail(ctx, resp, err)
	}
	content := blob.Content
	switch blob.GetEncoding() {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(content) // newlines are skipped
		if err != nil {
			return "", &Error{Message: fmt.Sprintf("GitHub sent blob %s in base64 that doesn't decode: %v", sha, err)}
		}
		content = string(decoded)
	case "utf-8", "":
	default:
		return "", &Error{Message: fmt.Sprintf("GitHub sent blob %s in an encoding Meridian doesn't read: %s", sha, blob.GetEncoding())}
	}
	g.blobs.add(cacheKey, content)
	return content, nil
}

// Commits is the branch's latest commits that touched path, newest first.
func (g *GitHub) Commits(ctx context.Context, repo Repo, path string, limit int) ([]Commit, error) {
	commits, _, err := g.listCommits(ctx, repo, path, limit)
	return commits, err
}

// BranchCommits is the newest BranchCommitsWindow commits of repo.Branch,
// newest first. A repository the installation can't read is ErrNotFound.
func (g *GitHub) BranchCommits(ctx context.Context, repo Repo) ([]Commit, error) {
	commits, resp, err := g.listCommits(ctx, repo, "", BranchCommitsWindow)
	if err != nil {
		return nil, unreadable(err, resp)
	}
	return commits, nil
}

// listCommits lists the branch's commits, those that touched path when it
// is set, newest first. Its response is for the caller to read the status.
func (g *GitHub) listCommits(ctx context.Context, repo Repo, path string, limit int) ([]Commit, *github.Response, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	list, resp, err := c.Repositories.ListCommits(cctx, owner, name, &github.CommitsListOptions{
		SHA: repo.Branch, Path: path, ListOptions: github.ListOptions{PerPage: limit},
	})
	if err != nil {
		return nil, resp, fail(ctx, resp, err)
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
	return commits, nil, nil
}

// FilesAt is the text of each file at each commit, nil where the path didn't
// exist at that commit, read filesPerQuery to a GraphQL request.
func (g *GitHub) FilesAt(ctx context.Context, repo Repo, refs []FileRef) (map[FileRef]*string, error) {
	texts := map[FileRef]*string{}
	var distinct []FileRef
	for _, ref := range refs {
		if _, seen := texts[ref]; !seen {
			texts[ref] = nil
			distinct = append(distinct, ref)
		}
	}
	if len(distinct) == 0 {
		return texts, nil
	}
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	for start := 0; start < len(distinct); start += filesPerQuery {
		batch := distinct[start:min(start+filesPerQuery, len(distinct))]
		found, err := g.filesBatch(ctx, cctx, c, owner, name, batch)
		if err != nil {
			return nil, err
		}
		for i, ref := range batch {
			if blob := found["f"+strconv.Itoa(i)]; blob != nil {
				texts[ref] = blob.Text
			}
		}
	}
	return texts, nil
}

type graphQLBlob struct {
	Text *string `json:"text"`
}

func (g *GitHub) filesBatch(ctx, cctx context.Context, c *github.Client, owner, name string, batch []FileRef) (map[string]*graphQLBlob, error) {
	variables := map[string]any{"owner": owner, "name": name}
	declarations := []string{"$owner: String!", "$name: String!"}
	fields := make([]string, 0, len(batch))
	for i, ref := range batch {
		n := strconv.Itoa(i)
		variables["e"+n] = ref.SHA + ":" + ref.Path
		declarations = append(declarations, "$e"+n+": String!")
		fields = append(fields, "f"+n+": object(expression: $e"+n+") { ... on Blob { text } }")
	}
	query := "query(" + strings.Join(declarations, ", ") + ") " +
		"{ repository(owner: $owner, name: $name) { " + strings.Join(fields, " ") + " } }"

	req, err := c.NewRequest(cctx, http.MethodPost, g.config().GraphQLURL(), map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, &Error{Message: "POST " + g.config().GraphQLURL() + ": " + err.Error()}
	}
	var answer struct {
		Data *struct {
			Repository map[string]*graphQLBlob `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	resp, err := c.Do(req, &answer)
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	if answer.Data == nil || answer.Data.Repository == nil {
		messages := make([]string, 0, len(answer.Errors))
		for _, e := range answer.Errors {
			messages = append(messages, e.Message)
		}
		if message := strings.Join(messages, "; "); message != "" {
			return nil, &Error{Message: message}
		}
		return nil, &Error{Message: "GitHub's GraphQL API answered without the repository"}
	}
	return answer.Data.Repository, nil
}

// RepoURL is where people browse a repository on the same host, such as an
// app's source.
func (g *GitHub) RepoURL(fullName string) string { return g.config().WebURL() + "/" + fullName }

// config is the settings in use.
func (g *GitHub) config() Config {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetConfig switches to c, such as the App Meridian just made for itself:
// later calls use it.
func (g *GitHub) SetConfig(c Config) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg, g.clients, g.appID, g.key = c, map[string]*github.Client{}, 0, nil
}

func (g *GitHub) CommitURL(fullName, sha string) string {
	return g.RepoURL(fullName) + "/commit/" + sha
}

// FileURL escapes each segment of ref and path, so a file named with # or ?
// still links to it.
func (g *GitHub) FileURL(fullName, ref, path string, line int) string {
	u := g.RepoURL(fullName) + "/blob/" + escapeSegments(ref) + "/" + escapeSegments(path)
	if line > 0 {
		u += "#L" + strconv.Itoa(line)
	}
	return u
}

func escapeSegments(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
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
	// An installation token GitHub refused to issue: ghinstallation leaves the
	// body unread.
	if e, ok := errors.AsType[*ghinstallation.HTTPError](err); ok && e.Response != nil {
		var body struct {
			Message string `json:"message"`
		}
		if e.Response.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(e.Response.Body, errorBodyLimit))
			e.Response.Body.Close()
			json.Unmarshal(raw, &body)
		}
		return e.Response, body.Message, true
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
		RetryAt: retryAt,
	}
}

func utc(t github.Timestamp) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}
