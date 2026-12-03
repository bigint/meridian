package githost

import (
	"context"
	"net/http"
	"sort"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v93/github"
)

// RepoInfo is a repository Meridian can read, for picking a service's source.
type RepoInfo struct {
	FullName       string `json:"full_name"`
	DefaultBranch  string `json:"default_branch"`
	Private        bool   `json:"private"`
	InstallationID int64  `json:"installation_id,omitempty"` // 0 with a token
}

// maxRepoPages bounds the listing: 100 repositories a page.
const maxRepoPages = 10

// Repos lists the repositories Meridian can read: across the App's
// installations, or the token's own.
func (g *GitHub) Repos(ctx context.Context) ([]RepoInfo, error) {
	var out []RepoInfo
	if g.config().Mode() != ModeApp {
		c, err := g.client(Repo{})
		if err != nil {
			return nil, err
		}
		opts := &github.RepositoryListByAuthenticatedUserOptions{ListOptions: github.ListOptions{PerPage: 100}}
		for page := 0; page < maxRepoPages; page++ {
			repos, resp, err := c.Repositories.ListByAuthenticatedUser(ctx, opts)
			if err != nil {
				return nil, fail(ctx, resp, err)
			}
			for _, r := range repos {
				out = append(out, RepoInfo{FullName: r.GetFullName(), DefaultBranch: r.GetDefaultBranch(), Private: r.GetPrivate()})
			}
			if resp.NextPage == 0 {
				break
			}
			opts.Page = resp.NextPage
		}
		return sorted(out), nil
	}
	apps, err := g.appClient()
	if err != nil {
		return nil, err
	}
	installs, resp, err := apps.Apps.ListInstallations(ctx, &github.ListOptions{PerPage: 100})
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	for _, in := range installs {
		c, err := g.client(Repo{InstallationID: in.GetID()})
		if err != nil {
			return nil, err
		}
		opts := &github.ListOptions{PerPage: 100}
		for page := 0; page < maxRepoPages; page++ {
			list, resp, err := c.Apps.ListRepos(ctx, opts)
			if err != nil {
				return nil, fail(ctx, resp, err)
			}
			for _, r := range list.Repositories {
				out = append(out, RepoInfo{FullName: r.GetFullName(), DefaultBranch: r.GetDefaultBranch(), Private: r.GetPrivate(), InstallationID: in.GetID()})
			}
			if resp.NextPage == 0 {
				break
			}
			opts.Page = resp.NextPage
		}
	}
	return sorted(out), nil
}

func sorted(r []RepoInfo) []RepoInfo {
	sort.Slice(r, func(i, j int) bool { return r[i].FullName < r[j].FullName })
	return r
}

// appClient is a client signed as the App itself, for its installations.
func (g *GitHub) appClient() (*github.Client, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.parseApp(); err != nil {
		return nil, err
	}
	api, err := g.cfg.apiURL()
	if err != nil {
		return nil, &Error{Message: err.Error()}
	}
	base := api.String()
	apps := ghinstallation.NewAppsTransportFromPrivateKey(g.base, g.appID, g.key)
	apps.BaseURL = base
	return github.NewClient(github.WithURLs(&base, nil), github.WithHTTPClient(&http.Client{Transport: apps, Timeout: g.timeout}))
}

// Branches lists repo's branches, at most 1,000.
func (g *GitHub) Branches(ctx context.Context, repo Repo) ([]string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	var out []string
	opts := &github.BranchListOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for page := 0; page < maxRepoPages; page++ {
		bs, resp, err := c.Repositories.ListBranches(cctx, owner, name, opts)
		if err != nil {
			return nil, fail(ctx, resp, err)
		}
		for _, b := range bs {
			out = append(out, b.GetName())
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return out, nil
}
