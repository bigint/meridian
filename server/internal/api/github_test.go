package api

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
	"github.com/bigint/meridian/server/internal/vault"
)

// fakeRepos lists two repositories and the branches of whichever is asked.
type fakeRepos struct {
	githost.Host
	asked githost.Repo
}

func (f *fakeRepos) Repos(context.Context) ([]githost.RepoInfo, error) {
	return []githost.RepoInfo{{FullName: "bigint/shop", DefaultBranch: "main", InstallationID: 7}, {FullName: "bigint/site", DefaultBranch: "trunk", Private: true, InstallationID: 7}}, nil
}

func (f *fakeRepos) Branches(_ context.Context, r githost.Repo) ([]string, error) {
	f.asked = r
	return []string{"main", "next"}, nil
}

func githubServer(t *testing.T) (*testServer, string, *time.Time) {
	t.Helper()
	s, cookie, now := clockedServer(t)
	v, err := vault.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s.deps.Vault = v
	s.deps.Git = &fakeRepos{}
	s.handler = NewHandler(s.deps)
	return s, cookie, now
}

func TestGitHubStatusBeforeTheApp(t *testing.T) {
	s, cookie, _ := githubServer(t)
	w := s.do("GET", "/api/github", "", cookie)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got GitHubStatus
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Connected || got.Slug != nil || got.InstallUrl != nil || !got.CanCreate {
		t.Fatalf("status = %+v", got)
	}
	u, err := url.Parse(got.CreateUrl)
	if err != nil || u.Scheme+"://"+u.Host+u.Path != "https://github.com/settings/apps/new" {
		t.Fatalf("create url = %q", got.CreateUrl)
	}
	if !github.CheckState(github.StateKey(testSecret), u.Query().Get("state"), s.deps.Now()) {
		t.Fatalf("the state doesn't check: %q", u.Query().Get("state"))
	}
	var m github.ManifestDoc
	if err := json.Unmarshal([]byte(got.Manifest), &m); err != nil {
		t.Fatal(err)
	}
	if m.HookAttributes.URL != "http://meridian.test/github/webhook" || m.RedirectURL != "http://meridian.test/github/callback" || !strings.HasPrefix(m.Name, "meridian-") {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestGitHubStatusWithTheApp(t *testing.T) {
	s, cookie, _ := githubServer(t)
	if err := github.SaveApp(context.Background(), s.deps.Store, s.deps.Vault, github.App{ID: 42, Slug: "meridian-x", PrivateKey: "KEY", WebhookSecret: "ws"}, s.deps.Now()); err != nil {
		t.Fatal(err)
	}
	w := s.do("GET", "/api/github", "", cookie)
	var got GitHubStatus
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Connected || got.Slug == nil || *got.Slug != "meridian-x" || got.InstallUrl == nil || *got.InstallUrl != "https://github.com/apps/meridian-x/installations/new" {
		t.Fatalf("status = %s", w.Body)
	}
	if strings.Contains(w.Body.String(), "KEY") || strings.Contains(w.Body.String(), `"ws"`) {
		t.Fatalf("the body holds a secret: %s", w.Body)
	}
	// Settings' connection reports the App from the database.
	b, _ := getSettings(t, s, cookie)
	if b.Connections.GitHub.Mode != "app" || b.Connections.GitHub.AppID == nil || *b.Connections.GitHub.AppID != "42" {
		t.Fatalf("connection = %+v", b.Connections.GitHub)
	}
}

func TestGitHubReposAndBranches(t *testing.T) {
	s, cookie, _ := githubServer(t)
	w := s.do("GET", "/api/github/repos", "", cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"full_name":"bigint/site"`) {
		t.Fatalf("repos: %d %s", w.Code, w.Body)
	}
	w = s.do("GET", "/api/github/repos/bigint/shop/branches?installation_id=7", "", cookie)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"branches":["main","next"]}` {
		t.Fatalf("branches: %d %s", w.Code, w.Body)
	}
	if asked := s.deps.Git.(*fakeRepos).asked; asked.FullName != "bigint/shop" || asked.InstallationID != 7 {
		t.Fatalf("asked for %+v", asked)
	}
}
