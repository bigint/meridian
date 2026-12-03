package api

import (
	"context"
	"errors"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
)

// GetGitHub says whether Meridian has a GitHub token, and where it comes
// from.
func (s *server) GetGitHub(ctx context.Context, _ GetGitHubRequestObject) (GetGitHubResponseObject, error) {
	from, err := s.gitHubFrom(ctx)
	if err != nil {
		return nil, err
	}
	out := GetGitHub200JSONResponse{Connected: from != nil, Mode: GitHubStatusMode("none")}
	if from != nil {
		out.Mode = GitHubStatusMode("token")
		t := GitHubStatusTokenFrom(*from)
		out.TokenFrom = &t
	}
	return out, nil
}

// gitHubFrom is where the token Meridian reaches GitHub with comes from, as
// UseGitHub sets it up: one kept in settings, else the environment's
// GITHUB_PAT; nil with neither.
func (s *server) gitHubFrom(ctx context.Context) (*IntegrationFrom, error) {
	token, err := github.LoadToken(ctx, s.Store, s.Vault)
	if err != nil {
		return nil, err
	}
	from := IntegrationFromSettings
	if token == "" {
		if s.GitHub.Token == "" {
			return nil, nil
		}
		from = IntegrationFromEnvironment
	}
	return &from, nil
}

func (s *server) useGitHub(ctx context.Context) error {
	if s.UseGitHub == nil {
		return nil
	}
	return s.UseGitHub(ctx)
}

// gitError is what a GitHub failure tells the browser: a githost.Error's
// message is written for people and holds no secret; anything else is not.
func gitError(err error) Error {
	var ge *githost.Error
	if errors.As(err, &ge) {
		return Error{Error: ge.Message}
	}
	return Error{Error: "GitHub didn't answer. Try again in a minute."}
}

func (s *server) ListGitHubRepos(ctx context.Context, _ ListGitHubReposRequestObject) (ListGitHubReposResponseObject, error) {
	if s.Git == nil {
		return ListGitHubRepos502JSONResponse{Error: "GitHub isn't connected."}, nil
	}
	repos, err := s.Git.Repos(ctx)
	if err != nil {
		s.Log.Warn("list GitHub repositories", "error", err)
		return ListGitHubRepos502JSONResponse(gitError(err)), nil
	}
	out := ListGitHubRepos200JSONResponse{Repos: make([]GitHubRepo, 0, len(repos))}
	for _, r := range repos {
		out.Repos = append(out.Repos, GitHubRepo{FullName: r.FullName, DefaultBranch: r.DefaultBranch, Private: r.Private})
	}
	return out, nil
}

func (s *server) ListGitHubBranches(ctx context.Context, req ListGitHubBranchesRequestObject) (ListGitHubBranchesResponseObject, error) {
	repo := githost.Repo{FullName: req.Owner + "/" + req.Repo}
	if s.Git == nil {
		return ListGitHubBranches502JSONResponse{Error: "GitHub isn't connected."}, nil
	}
	branches, err := s.Git.Branches(ctx, repo)
	if err != nil {
		s.Log.Warn("list GitHub branches", "repo", repo.FullName, "error", err)
		return ListGitHubBranches502JSONResponse(gitError(err)), nil
	}
	if branches == nil {
		branches = []string{}
	}
	return ListGitHubBranches200JSONResponse{Branches: branches}, nil
}
