package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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
	state := github.NewState(github.StateKey(s.Config.SecretKey), s.clock())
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
	mode, _, from, err := s.gitHubMode(ctx)
	if err != nil {
		return nil, err
	}
	out.Mode, out.TokenFrom = GitHubStatusMode(mode), from
	return out, nil
}

// gitHubMode is how Meridian reaches GitHub, as UseGitHub sets it up: the
// App it made for itself, the environment's App, a token kept in settings,
// or the environment's token, in that order. It returns the App's id, or
// where the token comes from.
func (s *server) gitHubMode(ctx context.Context) (GitHubConnectionMode, *string, *GitHubStatusTokenFrom, error) {
	app, err := github.LoadApp(ctx, s.Store, s.Vault)
	switch {
	case err == nil:
		id := strconv.FormatInt(app.ID, 10)
		return GitHubConnectionModeApp, &id, nil, nil
	case !errors.Is(err, github.ErrNoApp):
		return "", nil, nil, err
	}
	if s.GitHub.Mode() == githost.ModeApp {
		id := s.GitHub.AppID
		return GitHubConnectionModeApp, &id, nil, nil
	}
	token, err := github.LoadToken(ctx, s.Store, s.Vault)
	if err != nil {
		return "", nil, nil, err
	}
	from := GitHubStatusTokenFromSettings
	if token == "" {
		if s.GitHub.Token == "" {
			return GitHubConnectionModeNone, nil, nil, nil
		}
		from = GitHubStatusTokenFromEnvironment
	}
	return GitHubConnectionModeToken, nil, &from, nil
}

// PutGitHubToken checks a personal access token with GitHub, then keeps it,
// sealed. It is used while Meridian has no GitHub App.
func (s *server) PutGitHubToken(ctx context.Context, req PutGitHubTokenRequestObject) (PutGitHubTokenResponseObject, error) {
	user, _ := UserFrom(ctx)
	token := ""
	if req.Body != nil {
		token = strings.TrimSpace(req.Body.Token)
	}
	switch {
	case token == "":
		return PutGitHubToken422JSONResponse{Errors: map[string][]string{"token": {"can't be blank"}}}, nil
	case s.Vault == nil:
		return PutGitHubToken422JSONResponse{Errors: map[string][]string{"token": {"can't be kept without MERIDIAN_SECRETS_KEY"}}}, nil
	}
	apiURL := s.GitHub.APIURL
	if apiURL == "" {
		apiURL = "https://api.github.com/"
	}
	login, err := github.CheckToken(ctx, &http.Client{Timeout: 15 * time.Second}, apiURL, token)
	if err != nil {
		return PutGitHubToken422JSONResponse{Errors: map[string][]string{"token": {err.Error()}}}, nil
	}
	if err := github.SaveToken(ctx, s.Store, s.Vault, token, s.clock()); err != nil {
		return nil, err
	}
	if err := s.useGitHub(ctx); err != nil {
		return nil, err
	}
	if err := s.record(ctx, user.ID, "github.token_saved", "Saved a GitHub token for "+login); err != nil {
		return nil, err
	}
	s.changed()
	return PutGitHubToken204Response{}, nil
}

// DeleteGitHubToken forgets the token kept in settings.
func (s *server) DeleteGitHubToken(ctx context.Context, _ DeleteGitHubTokenRequestObject) (DeleteGitHubTokenResponseObject, error) {
	user, _ := UserFrom(ctx)
	if err := github.DeleteToken(ctx, s.Store); err != nil {
		return nil, err
	}
	if err := s.useGitHub(ctx); err != nil {
		return nil, err
	}
	if err := s.record(ctx, user.ID, "github.token_deleted", "Removed the GitHub token"); err != nil {
		return nil, err
	}
	s.changed()
	return DeleteGitHubToken204Response{}, nil
}

func (s *server) useGitHub(ctx context.Context) error {
	if s.UseGitHub == nil {
		return nil
	}
	return s.UseGitHub(ctx)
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
