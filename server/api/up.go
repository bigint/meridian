package api

import (
	"net/http"

	"github.com/bigint/meridian/server/httpapi"
)

func (s *AppState) upRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /up", Handler: s.handleUp},
	}
}

// handleUp is the health check.
func (s *AppState) handleUp(w http.ResponseWriter, r *http.Request) error {
	status, body := http.StatusOK, "ok"
	if err := s.Store.Ping(r.Context()); err != nil {
		status, body = http.StatusServiceUnavailable, "starting"
	}
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
	return nil
}
