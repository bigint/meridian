package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/github"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
)

func (s *AppState) githubRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/github", Handler: s.handleGithubGet},
		{Pattern: "PUT /api/github/app", Handler: s.handleGithubAppSave},
		{Pattern: "DELETE /api/github/app", Handler: s.handleGithubAppDelete},
		{Pattern: "GET /api/github/installations", Handler: s.handleGithubInstallations},
		{Pattern: "GET /api/github/repos", Handler: s.handleGithubRepos},
		{Pattern: "GET /api/github/repos/{owner}/{repo}/branches", Handler: s.handleGithubBranches},
	}
}

// handleGithubGet is the GitHub App, if Meridian has one.
func (s *AppState) handleGithubGet(w http.ResponseWriter, r *http.Request) error {
	record, err := github.Load(r.Context(), s.Store.Read())
	if err != nil {
		return err
	}
	_, connected := s.Git.App()
	var app *model.GitHubApp
	if record != nil {
		app = &model.GitHubApp{
			InstallURL: record.InstallURL(),
			Name:       record.Name,
			HTMLURL:    record.HTMLURL,
			Owner:      record.Owner,
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.GitHubStatus{
		Connected:  connected,
		App:        app,
		WebhookURL: github.WebhookURL(s.Config),
	})
}

// githubFailure: its message is written for people and holds no secret.
func githubFailure(err error) error {
	var gitErr *githost.Error
	if !errors.As(err, &gitErr) {
		return httpapi.ErrInternal(err)
	}
	if errors.Is(err, githost.ErrNotFound) {
		return httpapi.ErrMessage(http.StatusConflict, gitErr.Message)
	}
	return httpapi.ErrUnavailable(gitErr.Message)
}

// handleGithubAppSave keeps the GitHub App made on GitHub, and points its webhook at Meridian.
func (s *AppState) handleGithubAppSave(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.GitHubAppInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	errs := form.FieldErrors{}
	appID, err := strconv.ParseInt(strings.TrimSpace(input.AppID), 10, 64)
	appIDOK := err == nil && appID > 0
	if !appIDOK {
		errs.Add("app_id", "isn't an App ID, the number on the App's page")
	}
	pem := strings.TrimSpace(input.PrivateKey)
	var key githost.AppKey
	keyOK := false
	if appIDOK {
		key, err = githost.AppKeyFromPEM(appID, pem)
		if err != nil {
			errs.Add("private_key", err.Error())
		} else {
			keyOK = true
		}
	}
	if !appIDOK || !keyOK {
		return errs
	}
	info, err := s.Git.AppInfo(ctx, key)
	if err != nil {
		return form.Invalid("private_key", "GitHub refused this App ID and key: "+err.Error())
	}
	// A secret of Meridian's own, told to GitHub, so nobody has to type one.
	bytes := make([]byte, 32)
	_, _ = rand.Read(bytes)
	secret := hex.EncodeToString(bytes)
	if err := s.Git.SetWebhook(ctx, key, github.WebhookURL(s.Config), secret); err != nil {
		return form.Invalid("base", "GitHub didn't take the App's webhook: "+err.Error())
	}
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := github.Save(ctx, tx, s.Vault, appID, info, pem, secret); err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "github.app_set", audit.Target{},
		map[string]any{"app": info.Slug})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	github.UseApp(ctx, s.Store, s.Vault, s.Git)
	slog.Info("kept the GitHub App", "app", info.Slug)
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleGithubAppDelete forgets the GitHub App; it stays on GitHub until deleted there.
func (s *AppState) handleGithubAppDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := github.Forget(ctx, tx); err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "github.app_delete", audit.Target{},
		map[string]any{})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	github.UseApp(ctx, s.Store, s.Vault, s.Git)
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleGithubInstallations is the accounts the GitHub App is installed on.
func (s *AppState) handleGithubInstallations(w http.ResponseWriter, r *http.Request) error {
	installations, err := s.Git.Installations(r.Context())
	if err != nil {
		slog.Warn("list the GitHub App's installations", "error", err.Error())
		return githubFailure(err)
	}
	list := model.GitHubInstallationList{Installations: []model.GitHubInstallation{}}
	for _, i := range installations {
		list.Installations = append(list.Installations, model.GitHubInstallation{
			AllRepositories: i.RepositorySelection == "all",
			Account:         i.Account,
			HTMLURL:         i.HTMLURL,
		})
	}
	return httpapi.WriteJSON(w, http.StatusOK, list)
}

// handleGithubRepos is the repositories the GitHub App can read.
func (s *AppState) handleGithubRepos(w http.ResponseWriter, r *http.Request) error {
	repos, err := s.Git.Repos(r.Context())
	if err != nil {
		slog.Warn("list GitHub repositories", "error", err.Error())
		return githubFailure(err)
	}
	list := model.GitHubRepoList{Repos: []model.GitHubRepo{}}
	for _, repo := range repos {
		list.Repos = append(list.Repos, model.GitHubRepo{
			FullName:      repo.FullName,
			DefaultBranch: repo.DefaultBranch,
			Private:       repo.Private,
		})
	}
	return httpapi.WriteJSON(w, http.StatusOK, list)
}

// handleGithubBranches is a repository's branches, at most 1,000.
func (s *AppState) handleGithubBranches(w http.ResponseWriter, r *http.Request) error {
	repo := r.PathValue("owner") + "/" + r.PathValue("repo")
	branches, err := s.Git.Branches(r.Context(), repo)
	if err != nil {
		slog.Warn("list GitHub branches", "repo", repo, "error", err.Error())
		return githubFailure(err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.GitHubBranchList{Branches: branches})
}
