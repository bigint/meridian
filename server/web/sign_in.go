package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/auth"
)

var open = []string{"/sign-in", "/setup"}

// Invite and reset links are opened signed out.
var openUnder = []string{"/join/", "/reset/"}

// signInRedirect sends a signed-out browser asking for a page to sign in first; false when it
// sent nothing. It only looks for the cookie: whether a session is real is the API's to say.
func signInRedirect(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if r.Method != http.MethodGet ||
		slices.Contains(open, path) ||
		slices.ContainsFunc(openUnder, func(prefix string) bool { return strings.HasPrefix(path, prefix) }) ||
		strings.HasPrefix(path, "/assets/") ||
		!acceptsHTML(r) {
		return false
	}
	if _, ok := auth.SessionToken(r.Header); ok {
		return false
	}
	here := r.URL.RequestURI()
	w.Header().Set("Location", "/sign-in?return_to="+url.QueryEscape(here))
	w.WriteHeader(http.StatusSeeOther)
	return true
}

func acceptsHTML(r *http.Request) bool {
	for _, value := range r.Header.Values("Accept") {
		if strings.Contains(value, "text/html") {
			return true
		}
	}
	return false
}
