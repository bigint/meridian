package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/httpapi"
)

// publicRoutes are the methods and paths open without a session.
var publicRoutes = [...][2]string{
	{http.MethodGet, "/api/session"},
	{http.MethodPost, "/api/session"},
	{http.MethodDelete, "/api/session"},
	{http.MethodGet, "/api/setup"},
	{http.MethodPost, "/api/setup"},
}

func isPublic(method string, path string) bool {
	for _, public := range publicRoutes {
		if public[0] == method && public[1] == path {
			return true
		}
	}
	return (method == http.MethodGet || method == http.MethodPost) && isLink(path)
}

// isLink: `/api/links/{token}`, with exactly one segment for the token.
func isLink(path string) bool {
	token, ok := strings.CutPrefix(path, "/api/links/")
	return ok && token != "" && !strings.Contains(token, "/")
}

// isProjectQuery: `/api/projects/{id}/query`, with exactly one segment for the id.
func isProjectQuery(path string) bool {
	return isProjectPath(path, "/query")
}

// isProjectPath: `/api/projects/{id}` and then `tail`, with exactly one segment for the id.
func isProjectPath(path string, tail string) bool {
	rest, ok := strings.CutPrefix(path, "/api/projects/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, tail)
	return ok && id != "" && !strings.Contains(id, "/")
}

// isAnyRole is what a Viewer may still send besides reads.
func isAnyRole(method string, path string) bool {
	switch method {
	case http.MethodPost:
		return path == "/api/query" || isProjectQuery(path)
	case http.MethodPut:
		return path == "/api/settings/user" || isProjectPath(path, "/notifications")
	}
	return false
}

// authenticate puts who signed in on each `/api/` request, or refuses it. It fails closed: a
// request without a session gets 401 before routing unless its method and path are public.
func (s *AppState) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		var (
			session *auth.Session
			user    *auth.User
			err     error
		)
		if token, ok := auth.SessionToken(r.Header); ok {
			session, user, err = s.Auth.ResumeSession(r.Context(), token)
		}
		switch {
		case err != nil:
			slog.Error("resume session failed",
				"request_id", r.Header.Get(httpapi.RequestIDHeader),
				"method", r.Method,
				"path", path,
				"error", err.Error(),
			)
			httpapi.ErrInternal(err).Respond(w)
			return
		case session != nil:
			reads := r.Method == http.MethodGet || r.Method == http.MethodHead
			if user.Role == auth.RoleViewer &&
				!reads &&
				!isPublic(r.Method, path) &&
				!isAnyRole(r.Method, path) {
				errNotAllowed.Respond(w)
				return
			}
			r = withCaller(r, &caller{User: *user, Session: *session})
		case isPublic(r.Method, path):
		default:
			httpapi.ErrNotSignedIn.Respond(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}
