// Package live serves the pages' live lines over WebSockets, and the log and traffic pages that
// open them.
package live

import (
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
)

// Viewers serves the pages' live lines: topics, builds, logs, stats and traffic, through the hub.
type Viewers struct {
	hub    *hub.Hub
	auth   *auth.Auth
	config *config.Config
}

func NewViewers(h *hub.Hub, a *auth.Auth, cfg *config.Config) *Viewers {
	return &Viewers{hub: h, auth: a, config: cfg}
}

// Routes is the pages' live line.
func (v *Viewers) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /live", Handler: v.serve},
	}
}
