package githost

import (
	"context"
	"sort"

	"github.com/google/go-github/v93/github"
)

// RepoInfo is a repository Meridian can read, for picking a service's source.
type RepoInfo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

// maxRepoPages bounds the listing: 100 repositories a page.
const maxRepoPages = 10

// Repos lists the repositories the token can read.
func (g *GitHub) Repos(ctx context.Context) ([]RepoInfo, error) {
	c, err := g.api()
	if err != nil {
		return nil, err
	}
	var out []RepoInfo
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
	sort.Slice(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out, nil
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
