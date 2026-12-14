package github

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/bigint/meridian/server/vault"
)

const webhookPath = "/hooks/github"

// appError wraps a store or secret error of saving or forgetting the App.
func appError(err error) error {
	return fmt.Errorf("github app: %w", err)
}

// App is the GitHub App Meridian keeps.
type App struct {
	AppID   int64
	Slug    string
	Name    string
	HTMLURL string
	Owner   string
}

// InstallURL is where the App is installed on an account.
func (a App) InstallURL() string {
	return fmt.Sprintf("https://github.com/apps/%s/installations/new", a.Slug)
}

// Load is the App, nil while there is none.
func Load(ctx context.Context, db store.DB) (*App, error) {
	var app App
	err := db.QueryRow(ctx,
		"SELECT app_id, slug, name, html_url, owner FROM github_app WHERE id = 1").
		Scan(&app.AppID, &app.Slug, &app.Name, &app.HTMLURL, &app.Owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &app, nil
}

// Save keeps the App, its key and its webhook secret.
func Save(ctx context.Context, db store.DB, v *vault.Vault, appID int64, info githost.AppInfo, pem string, webhookSecret string) error {
	now := store.Now()
	_, err := db.Exec(ctx,
		`INSERT INTO github_app (id, app_id, slug, name, html_url, owner, created_at, updated_at)
           VALUES (1, $1, $2, $3, $4, $5, $6, $6)
         ON CONFLICT (id) DO UPDATE SET app_id = $1, slug = $2, name = $3, html_url = $4,
           owner = $5, updated_at = $6`,
		appID, info.Slug, info.Name, info.HTMLURL, info.Owner.Login, now)
	if err != nil {
		return appError(err)
	}
	if err := vault.PutSecret(ctx, db, v, vault.SecretGitHubAppKey, pem, now); err != nil {
		return appError(err)
	}
	if err := vault.PutSecret(ctx, db, v, vault.SecretGitHubWebhook, webhookSecret, now); err != nil {
		return appError(err)
	}
	return nil
}

// Forget drops the App, its key and its webhook secret. The App stays on GitHub until someone
// deletes it there.
func Forget(ctx context.Context, db store.DB) error {
	if _, err := db.Exec(ctx, "DELETE FROM github_app WHERE id = 1"); err != nil {
		return appError(err)
	}
	if err := vault.DeleteSecret(ctx, db, vault.SecretGitHubAppKey); err != nil {
		return appError(err)
	}
	if err := vault.DeleteSecret(ctx, db, vault.SecretGitHubWebhook); err != nil {
		return appError(err)
	}
	return nil
}

// key is the App's key, nil while there is none.
func key(ctx context.Context, st *store.Store, v *vault.Vault) (*githost.AppKey, error) {
	app, err := Load(ctx, st.Read())
	if err != nil || app == nil {
		return nil, err
	}
	pem, err := vault.GetSecret(ctx, st.Read(), v, vault.SecretGitHubAppKey)
	if err != nil || pem == "" {
		return nil, err
	}
	key, err := githost.AppKeyFromPEM(app.AppID, pem)
	if err != nil {
		return nil, err
	}
	return &key, nil
}

// UseApp loads the App's key into git, or leaves git without one when there is none or it
// can't be read.
func UseApp(ctx context.Context, st *store.Store, v *vault.Vault, git *githost.GitHub) {
	app, err := key(ctx, st, v)
	if err != nil {
		slog.Error("load the GitHub App", "error", err.Error())
	}
	if app != nil {
		slog.Info("Git host", "github_app", app.AppID)
	} else {
		slog.Info("Git host", "github_app", "none")
	}
	git.SetApp(app)
}

// lookEvery is how soon a replica takes up an App saved or forgotten on another.
const lookEvery = 15 * time.Second

// savedAt is when the App was last saved, nil while there is none.
func savedAt(ctx context.Context, st *store.Store) (*time.Time, error) {
	var at time.Time
	err := st.Read().QueryRow(ctx, "SELECT updated_at FROM github_app WHERE id = 1").Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// sameTime says whether two saves are the same: both none, or both at one time.
func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// Spawn: every replica holds the App's key in memory; this loads it again once another replica
// saves or forgets the App.
func Spawn(s *Handler, t *tasks.Tasks) {
	group := t.Group("github app")
	ctx := group.Context()
	group.Go(func() {
		seen, err := savedAt(ctx, s.Store)
		known := err == nil
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(lookEvery):
			}
			at, err := savedAt(ctx, s.Store)
			if err != nil {
				slog.Warn("look for a changed GitHub App", "error", err.Error())
				continue
			}
			if !known || !sameTime(seen, at) {
				UseApp(ctx, s.Store, s.Vault, s.Git)
				seen, known = at, true
			}
		}
	})
}

// webhookSecret is the App's webhook secret, empty when there is none to check against.
func webhookSecret(ctx context.Context, st *store.Store, v *vault.Vault) string {
	secret, err := vault.GetSecret(ctx, st.Read(), v, vault.SecretGitHubWebhook)
	if err != nil {
		slog.Error("open the GitHub webhook secret", "error", err.Error())
		return ""
	}
	return secret
}

// WebhookURL is where GitHub sends the App's webhooks: the webhook path under Meridian's URL.
func WebhookURL(cfg *config.Config) string {
	return cfg.URL.ResolveReference(&url.URL{Path: strings.TrimPrefix(webhookPath, "/")}).String()
}
