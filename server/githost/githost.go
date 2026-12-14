// Package githost talks to GitHub as Meridian's GitHub App.
package githost

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
)

const apiURL = "https://api.github.com/"

const notConnected = "GitHub isn't connected: create the GitHub App in Settings → GitHub"

// GitHub is the App and its installations' tokens, shared by every caller.
type GitHub struct {
	appLock sync.RWMutex
	app     *AppKey
	// Never held while waiting on GitHub.
	installsLock sync.Mutex
	installs     installs
	clients      clients
}

// Reasons an [Error] can have; check them with errors.Is.
var (
	// ErrNotFound is a repository or branch that isn't there, or that the App may not read.
	ErrNotFound = errors.New("github: not found")
	// ErrUnauthorized is GitHub refusing the App's own credentials: its key or the App is gone.
	ErrUnauthorized = errors.New("github: unauthorized")
)

// ErrNoBranch is for a service that builds no repository branch.
var ErrNoBranch error = &Error{Message: "The service builds no repository branch.", reason: ErrNotFound}

// ErrTooManyFiles is a comparison that lists so many files it may have left some out.
var ErrTooManyFiles = errors.New("github: the comparison lists too many files")

// Error is why GitHub couldn't answer. Its message never carries a credential: the project's page
// shows it as it is.
type Error struct {
	Message string
	// ErrNotFound, ErrUnauthorized, or nil for any other failure.
	reason error
}

func (e *Error) Error() string {
	return e.Message
}

func (e *Error) Unwrap() error {
	return e.reason
}

func newError(message string) *Error {
	return &Error{Message: message}
}

// Repo is a repository the App can read.
type Repo struct {
	FullName      string
	DefaultBranch string
	Private       bool
}

// Commit is a branch's head.
type Commit struct {
	SHA     string
	Message string
}

// A comparison that lists this many may have left some out.
const maxComparedFiles = 300

// New returns a GitHub with no App yet.
func New() *GitHub {
	return &GitHub{
		installs: newInstalls(),
		clients:  newClients(),
	}
}

// SetApp sets the App, or none with nil, and forgets the installations.
func (g *GitHub) SetApp(app *AppKey) {
	g.appLock.Lock()
	g.app = app
	g.appLock.Unlock()
	g.ForgetInstallations()
}

// App is the App's key, if there is one.
func (g *GitHub) App() (AppKey, bool) {
	g.appLock.RLock()
	defer g.appLock.RUnlock()
	if g.app == nil {
		return AppKey{}, false
	}
	return *g.app, true
}

// Head is a branch's newest commit.
func (g *GitHub) Head(ctx context.Context, repo string, branch string) (Commit, error) {
	type details struct {
		Message string `json:"message"`
	}
	type branchCommit struct {
		SHA    string  `json:"sha"`
		Commit details `json:"commit"`
	}
	type branchAnswer struct {
		Commit branchCommit `json:"commit"`
	}
	owner, name, err := splitRepo(repo)
	if err != nil {
		return Commit{}, err
	}
	u := endpoint("repos", owner, name, "branches", branch)
	answer, _, err := getJSON[branchAnswer](ctx, g, u, asOwner(owner))
	if err != nil {
		return Commit{}, err
	}
	return Commit{SHA: answer.Commit.SHA, Message: answer.Commit.Commit.Message}, nil
}

// ChangedFiles lists the files changed from base to head. A renamed file is under both its names.
// It fails with [ErrTooManyFiles] when there are more than GitHub lists.
func (g *GitHub) ChangedFiles(ctx context.Context, repo string, base string, head string) ([]string, error) {
	type file struct {
		Filename         string  `json:"filename"`
		PreviousFilename *string `json:"previous_filename"`
	}
	type comparison struct {
		Files []file `json:"files"`
	}
	owner, name, err := splitRepo(repo)
	if err != nil {
		return nil, err
	}
	u := endpoint("repos", owner, name, "compare", base+"..."+head)
	// The files are on the first page whatever its size; one commit a page keeps it small.
	appendQuery(u, "per_page", "1")
	compared, _, err := getJSON[comparison](ctx, g, u, asOwner(owner))
	if err != nil {
		return nil, err
	}
	if len(compared.Files) >= maxComparedFiles {
		return nil, ErrTooManyFiles
	}
	files := []string{}
	for _, f := range compared.Files {
		files = append(files, f.Filename)
		if f.PreviousFilename != nil {
			files = append(files, *f.PreviousFilename)
		}
	}
	return files, nil
}

// Repos lists every repository the App's installations can read, by name.
func (g *GitHub) Repos(ctx context.Context) ([]Repo, error) {
	type listed struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
	}
	type page struct {
		Repositories []listed `json:"repositories"`
	}
	installations, err := g.Installations(ctx)
	if err != nil {
		return nil, err
	}
	repos := []Repo{}
	for _, install := range installations {
		u := endpoint("installation", "repositories")
		found, err := getPages(ctx, g, u, asInstallation(install.ID), func(p page) []listed {
			return p.Repositories
		})
		if err != nil {
			return nil, err
		}
		for _, r := range found {
			repos = append(repos, Repo{
				FullName:      r.FullName,
				DefaultBranch: r.DefaultBranch,
				Private:       r.Private,
			})
		}
	}
	slices.SortStableFunc(repos, func(a, b Repo) int {
		return strings.Compare(a.FullName, b.FullName)
	})
	return repos, nil
}

// Branches lists a repository's branches.
func (g *GitHub) Branches(ctx context.Context, repo string) ([]string, error) {
	type listed struct {
		Name string `json:"name"`
	}
	owner, name, err := splitRepo(repo)
	if err != nil {
		return nil, err
	}
	u := endpoint("repos", owner, name, "branches")
	found, err := getPages(ctx, g, u, asOwner(owner), func(p []listed) []listed {
		return p
	})
	if err != nil {
		return nil, err
	}
	branches := []string{}
	for _, b := range found {
		branches = append(branches, b.Name)
	}
	return branches, nil
}

// An API URL with each segment escaped as one path segment.
func endpoint(segments ...string) *url.URL {
	u, err := url.Parse(apiURL)
	if err != nil {
		panic("apiURL is a URL")
	}
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		escaped[i] = url.PathEscape(segment)
	}
	u.Path = "/" + strings.Join(segments, "/")
	u.RawPath = "/" + strings.Join(escaped, "/")
	return u
}

// Adds name=value to a URL's query, after what it already has.
func appendQuery(u *url.URL, name string, value string) {
	pair := url.QueryEscape(name) + "=" + url.QueryEscape(value)
	if u.RawQuery == "" {
		u.RawQuery = pair
		return
	}
	u.RawQuery += "&" + pair
}

// Every entry of every page, following GitHub's next links on the same origin, until a page has
// none.
func getPages[P any, T any](ctx context.Context, g *GitHub, u *url.URL, who sender, unwrap func(P) []T) ([]T, error) {
	appendQuery(u, "per_page", "100")
	var out []T
	next := u
	for next != nil {
		current := next
		next = nil
		page, link, err := getJSON[P](ctx, g, current, who)
		if err != nil {
			return nil, err
		}
		entries := unwrap(page)
		if len(entries) == 0 {
			break
		}
		out = append(out, entries...)
		if link == "" {
			continue
		}
		if found, ok := nextPage(link); ok && sameOrigin(found, current) {
			next = found
		}
	}
	return out, nil
}

func splitRepo(repo string) (string, string, error) {
	owner, name, found := strings.Cut(repo, "/")
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", newError(fmt.Sprintf("%q isn't a repository's owner/name", repo))
	}
	return owner, name, nil
}

func sameOrigin(a *url.URL, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// A URL's port, or its scheme's when it names none.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch u.Scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}
