package github

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// ManifestDoc is a GitHub App manifest: what the App Meridian makes for
// itself may do and where GitHub sends its pushes.
type ManifestDoc struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	HookAttributes struct {
		URL    string `json:"url"`
		Active bool   `json:"active"`
	} `json:"hook_attributes"`
	RedirectURL        string            `json:"redirect_url"`
	Public             bool              `json:"public"`
	DefaultPermissions map[string]string `json:"default_permissions"`
	DefaultEvents      []string          `json:"default_events"`
}

// Manifest is the manifest for the App named name, for a Meridian at
// meridianURL: push events, and contents and metadata read.
func Manifest(meridianURL, name string) ManifestDoc {
	base := strings.TrimSuffix(meridianURL, "/")
	m := ManifestDoc{
		Name: name, URL: base, RedirectURL: base + "/github/callback",
		DefaultPermissions: map[string]string{"contents": "read", "metadata": "read"},
		DefaultEvents:      []string{"push"},
	}
	m.HookAttributes.URL = base + "/github/webhook"
	m.HookAttributes.Active = true
	return m
}

// App is the GitHub App Meridian made for itself.
type App struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	PrivateKey    string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
}

// The names App is kept under in global_secrets.
const (
	secretAppID   = "github_app_id"
	secretKey     = "github_private_key"
	secretWebhook = "github_webhook_secret"
	secretSlug    = "github_slug"
)

// ErrNoApp is LoadApp's answer before an App was made.
var ErrNoApp = errors.New("github: no GitHub App yet")

// Convert trades the code GitHub's manifest flow redirects with for the new
// App's credentials. apiURL is GitHub's API, such as https://api.github.com/.
func Convert(ctx context.Context, client *http.Client, apiURL, code string) (App, error) {
	u := strings.TrimSuffix(apiURL, "/") + "/app-manifests/" + url.PathEscape(code) + "/conversions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return App{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := client.Do(req)
	if err != nil {
		return App{}, fmt.Errorf("github: convert the manifest: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusCreated {
		return App{}, fmt.Errorf("github: convert the manifest: GitHub answered %d", res.StatusCode)
	}
	var app App
	if err := json.Unmarshal(body, &app); err != nil || app.ID == 0 || app.PrivateKey == "" {
		return App{}, fmt.Errorf("github: convert the manifest: an answer without the App")
	}
	return app, nil
}

// SaveApp seals app into global_secrets.
func SaveApp(ctx context.Context, st *store.Store, v *vault.Vault, app App, now time.Time) error {
	if v == nil {
		return errors.New("github: keeping the App's key needs MERIDIAN_SECRETS_KEY")
	}
	values := map[string]string{
		secretAppID: strconv.FormatInt(app.ID, 10), secretKey: app.PrivateKey,
		secretWebhook: app.WebhookSecret, secretSlug: app.Slug,
	}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		for name, value := range values {
			nonce, ct, err := v.SealGlobal(name, value)
			if err != nil {
				return err
			}
			if err := q.PutGlobalSecret(ctx, db.PutGlobalSecretParams{Name: name, Nonce: nonce, Ciphertext: ct, UpdatedAt: store.Time{Time: now}}); err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadApp opens the App from global_secrets: ErrNoApp before one was made.
func LoadApp(ctx context.Context, st *store.Store, v *vault.Vault) (App, error) {
	if v == nil {
		return App{}, ErrNoApp
	}
	q := db.New(st.ReadDB())
	get := func(name string) (string, error) {
		row, err := q.GetGlobalSecret(ctx, name)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNoApp
		} else if err != nil {
			return "", err
		}
		return v.OpenGlobal(name, row.Nonce, row.Ciphertext)
	}
	var app App
	id, err := get(secretAppID)
	if err != nil {
		return App{}, err
	}
	if app.ID, err = strconv.ParseInt(id, 10, 64); err != nil {
		return App{}, fmt.Errorf("github: app id: %w", err)
	}
	if app.PrivateKey, err = get(secretKey); err != nil {
		return App{}, err
	}
	if app.WebhookSecret, err = get(secretWebhook); err != nil {
		return App{}, err
	}
	if app.Slug, err = get(secretSlug); err != nil {
		return App{}, err
	}
	return app, nil
}
