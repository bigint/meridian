// Package api is the web app's JSON API under /api/, the health check, and the gate that checks
// each /api/ request's session.
package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/httpapi"
)

// routes is every route of the API's own.
func (s *AppState) routes() httpapi.Routes {
	return slices.Concat(
		s.upRoutes(),
		s.sessionRoutes(),
		s.settingsRoutes(),
		s.notificationsRoutes(),
		s.usersRoutes(),
		s.auditRoutes(),
		s.jumpRoutes(),
		s.boardRoutes(),
		s.worldmapRoutes(),
		s.serversRoutes(),
		s.jointokensRoutes(),
		s.logsRoutes(),
		s.historyRoutes(),
		s.databaseRoutes(),
		s.githubRoutes(),
		s.projectsRoutes(),
		s.servicesRoutes(),
		s.domainsRoutes(),
		s.cloudflareRoutes(),
		s.queryRoutes(),
	)
}

// Router is the API's routes and the others given, behind the auth gate. The caller wraps it in
// the site's middleware.
func (s *AppState) Router(others httpapi.Routes) http.Handler {
	mux := httpapi.NewMux()
	mux.Add(s.routes())
	mux.Add(others)
	mux.WrongMethod = s.wrongMethod
	mux.NotFound = s.unrouted
	return s.authenticate(mux)
}

// wrongMethod is 405 for the agents' routes; elsewhere the same as an unknown path.
func (s *AppState) wrongMethod(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/agent/") {
		httpapi.ErrWrongMethod.Respond(w)
		return
	}
	s.unrouted(w, r)
}

// unrouted is 404 for an unknown /api/ path; any other path is a web page.
func (s *AppState) unrouted(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		httpapi.ErrRouteNotFound.Respond(w)
		return
	}
	s.Web.ServeHTTP(w, r)
}
