package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/vault"
)

// StateKey is the key NewState signs with, derived from MERIDIAN_SECRET_KEY.
func StateKey(secretKeyBase string) []byte {
	return auth.DeriveKey(secretKeyBase, "github manifest state", 32)
}

// StateTTL is how long a Create GitHub App form works.
const StateTTL = time.Hour

// NewState is the manifest flow's state: when it was made, signed with key.
func NewState(key []byte, now time.Time) string {
	ts := strconv.FormatInt(now.Unix(), 10)
	return ts + "." + stateMAC(key, ts)
}

// CheckState says whether state is one NewState made with key within
// StateTTL of now.
func CheckState(key []byte, state string, now time.Time) bool {
	ts, mac, ok := strings.Cut(state, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(stateMAC(key, ts))) {
		return false
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	made := time.Unix(unix, 0)
	return !made.After(now.Add(time.Minute)) && now.Sub(made) <= StateTTL
}

func stateMAC(key []byte, ts string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("github manifest state " + ts))
	return hex.EncodeToString(m.Sum(nil))
}

// Callback is GET /github/callback, where GitHub sends the browser back with
// a code after the App is made. It keeps the App's credentials and goes on
// to install it.
type Callback struct {
	Store    *store.Store
	Vault    *vault.Vault
	HTTP     *http.Client
	APIURL   string // GitHub's API
	WebURL   string // GitHub's site, for the install page
	StateKey []byte
	Now      func() time.Time
	Log      *slog.Logger
	// Apply starts using app; may be nil.
	Apply func(context.Context, App)
}

func (c *Callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !CheckState(c.StateKey, q.Get("state"), c.Now()) {
		http.Error(w, "This link has expired. Start again from Settings → GitHub.", http.StatusBadRequest)
		return
	}
	app, err := Convert(r.Context(), c.HTTP, c.APIURL, q.Get("code"))
	if err == nil {
		err = SaveApp(r.Context(), c.Store, c.Vault, app, c.Now())
	}
	if err != nil {
		if c.Log != nil {
			c.Log.Error("github app", "error", err)
		}
		http.Error(w, "Meridian couldn't keep the GitHub App: "+err.Error(), http.StatusBadGateway)
		return
	}
	if c.Apply != nil {
		c.Apply(r.Context(), app)
	}
	http.Redirect(w, r, InstallURL(c.WebURL, app.Slug), http.StatusSeeOther)
}

// InstallURL is where the App is installed on an account's repositories.
func InstallURL(webURL, slug string) string {
	return strings.TrimSuffix(webURL, "/") + "/apps/" + slug + "/installations/new"
}
