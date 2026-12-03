package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
)

// GetGitHub says whether Meridian has made its GitHub App and, before it
// has, what the Create GitHub App form posts to github.com.
func (s *server) GetGitHub(ctx context.Context, _ GetGitHubRequestObject) (GetGitHubResponseObject, error) {
	webURL := s.GitHub.WebURL()
	base := ""
	if s.Config.URL != nil {
		base = s.Config.URL.String()
	}
	m := github.Manifest(base, appName())
	manifest, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	state := github.NewState(github.StateKey(s.Config.SecretKeyBase), s.clock())
	out := GetGitHub200JSONResponse{
		CreateUrl: strings.TrimSuffix(webURL, "/") + "/settings/apps/new?state=" + url.QueryEscape(state),
		Manifest:  string(manifest),
		CanCreate: s.Vault != nil,
	}
	app, err := github.LoadApp(ctx, s.Store, s.Vault)
	switch {
	case errors.Is(err, github.ErrNoApp):
	case err != nil:
		return nil, err
	default:
		install := github.InstallURL(webURL, app.Slug)
		out.Connected, out.Slug, out.InstallUrl = true, &app.Slug, &install
	}
	return out, nil
}

// appName is a name for a new App: GitHub wants it unique across GitHub.
func appName() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic("api: no randomness: " + err.Error())
	}
	return "meridian-" + hex.EncodeToString(b)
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
		out.Repos = append(out.Repos, GitHubRepo{FullName: r.FullName, DefaultBranch: r.DefaultBranch, Private: r.Private, InstallationId: r.InstallationID})
	}
	return out, nil
}

func (s *server) ListGitHubBranches(ctx context.Context, req ListGitHubBranchesRequestObject) (ListGitHubBranchesResponseObject, error) {
	repo := githost.Repo{FullName: req.Owner + "/" + req.Repo}
	if req.Params.InstallationId != nil {
		repo.InstallationID = *req.Params.InstallationId
	}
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
