// Package githost reads a service's source repository from a Git host
// through its API, never by cloning: the branch head, the newest commit, a
// tarball of a commit, and the repositories and branches there are to pick
// from. GitHub is the only implementation.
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

// Commit is one commit on a branch.
type Commit struct {
	SHA, Author string
	CommittedAt time.Time // the committer's date, else the author's
	Message     string
}

// Host is the seam between Meridian and a Git host. GitHub is the only implementation.
type Host interface {
	HeadSHA(ctx context.Context, repo Repo) (string, error)
	Commits(ctx context.Context, repo Repo, limit int) ([]Commit, error)       // the branch's, newest first
	Tarball(ctx context.Context, repo Repo, sha string) (io.ReadCloser, error) // a gzip tar of the commit, streamed; the caller closes it
	Repos(ctx context.Context) ([]RepoInfo, error)                             // across the App's installations, or the token's own
	Branches(ctx context.Context, repo Repo) ([]string, error)
}

var (
	ErrNotFound    = errors.New("githost: not found")
	ErrRateLimited = errors.New("githost: rate limited")
)

// Error is every error a Host returns, except the caller's context ending.
// Its Message is what the project's page shows; it never carries a
// credential.
type Error struct {
	Message string // what the project's page shows
	Kind    error  // nil, ErrNotFound or ErrRateLimited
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
