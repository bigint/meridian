// Package githost reads infrastructure repositories from a Git host through
// its API, never by cloning: the branch head, the tree, blobs by SHA, the
// commits that touched a file, workflow runs, and batches of file texts, and
// writes commits, branches, pull requests and secrets (write.go). GitHub is
// the only implementation. See contributing/decisions.md, entries 4,
// 44, 52, 53 and 54.
package githost

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strings"
	"time"
)

// Repo is one repository as a project names it.
type Repo struct {
	FullName       string // owner/name
	Branch         string
	InstallationID int64 // 0: none
}

// Commit is one commit that touched a path.
type Commit struct {
	SHA, Author string
	CommittedAt time.Time // the committer's date, else the author's
	Message     string
}

// Entry is one file in a tree.
type Entry struct{ Path, SHA string }

// FileRef is one file at one commit.
type FileRef struct{ SHA, Path string }

// WorkflowRun is a GitHub Actions run, in the fields Meridian reads.
type WorkflowRun struct {
	ID           int64
	Path         string // .github/workflows/meridian-deploy.yml
	HeadSHA      string
	HeadBranch   string
	Event        string // push, workflow_dispatch, …
	Status       string
	Conclusion   string // "" until it has one
	DisplayTitle string
	HTMLURL      string
	RunStartedAt time.Time // zero: none
	UpdatedAt    time.Time
}

// Host is the seam between Meridian and a Git host. GitHub is the only implementation.
type Host interface {
	HeadSHA(ctx context.Context, repo Repo) (string, error)
	WorkflowRuns(ctx context.Context, repo Repo) ([]WorkflowRun, error) // the branch's latest 20, newest first
	Tree(ctx context.Context, repo Repo, sha string) ([]Entry, error)   // blobs only
	Blob(ctx context.Context, repo Repo, sha string) (string, error)
	Commits(ctx context.Context, repo Repo, path string, limit int) ([]Commit, error)    // newest first
	BranchCommits(ctx context.Context, repo Repo) ([]Commit, error)                      // the branch's newest BranchCommitsWindow, newest first; ErrNotFound: the installation can't read the repository
	FilesAt(ctx context.Context, repo Repo, refs []FileRef) (map[FileRef]*string, error) // nil: not there at that commit
	DefaultBranch(ctx context.Context, repo Repo) (string, error)                        // ErrNotFound: the installation can't read the repository
	Tarball(ctx context.Context, repo Repo, sha string) (io.ReadCloser, error)           // a gzip tar of the commit, streamed; the caller closes it
	Repos(ctx context.Context) ([]RepoInfo, error)                                       // across the App's installations, or the token's own
	Branches(ctx context.Context, repo Repo) ([]string, error)
	RepoURL(fullName string) string
	CommitURL(fullName, sha string) string
	FileURL(fullName, ref, path string, line int) string // line 0: none
}

// BranchCommitsWindow is how many of a branch's newest commits
// BranchCommits lists.
const BranchCommitsWindow = 20

var (
	ErrNotFound    = errors.New("githost: not found")
	ErrRateLimited = errors.New("githost: rate limited")
)

// Error is every error a Host returns, except the caller's context ending.
// Its Message is what the project's page shows; it never carries a
// credential.
type Error struct {
	Message string    // what the project's page shows
	Kind    error     // nil, ErrNotFound or ErrRateLimited
	RetryAt time.Time // set with ErrRateLimited
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Kind }

// Mode is how Meridian authenticates to GitHub.
type Mode string

const (
	ModeApp   Mode = "app"
	ModeToken Mode = "token"
	ModeNone  Mode = "none"
)

// defaultAPIURL is GitHub's own API, used when Config.APIURL is empty.
const defaultAPIURL = "https://api.github.com/"

// Config is how to reach GitHub: as an App (an installation token per
// project) or with one personal access token.
type Config struct {
	AppID, PrivateKey, Token, APIURL string
}

// Mode is app when AppID and PrivateKey are set, even with a token; else
// token when Token is set; else none.
func (c Config) Mode() Mode {
	switch {
	case c.AppID != "" && c.PrivateKey != "":
		return ModeApp
	case c.Token != "":
		return ModeToken
	}
	return ModeNone
}

func (c Config) apiURL() (*url.URL, error) {
	raw := c.APIURL
	if raw == "" {
		raw = defaultAPIURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("GITHUB_API_URL isn't a URL such as https://api.github.com/")
	}
	return u, nil
}

// WebURL is where people browse the API's repositories: api.github.com and
// api.<name>.ghe.com drop the "api.", and Enterprise Server drops /api/v3.
func (c Config) WebURL() string {
	u, err := c.apiURL()
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: strings.TrimPrefix(u.Host, "api.")}).String()
}

// GraphQLURL is the GraphQL endpoint beside the API: /graphql on
// api.github.com and api.<name>.ghe.com, /api/graphql on Enterprise Server
// (/api/v3).
func (c Config) GraphQLURL() string {
	u, err := c.apiURL()
	if err != nil {
		return ""
	}
	path := strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/v3")
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: path + "/graphql"}).String()
}
