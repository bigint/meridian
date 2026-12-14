package telemetry

import (
	"net/http"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/world"
)

// Handler takes the agents' rows into ClickHouse.
type Handler struct {
	Store      *store.Store
	Clickhouse *clickhouse.Client
	World      *world.Worlds
}

// Routes takes the agents' rows. One resolver for the routes, so its answers are shared.
func (s *Handler) Routes() httpapi.Routes {
	resolver := newResolver()
	return httpapi.Routes{
		{
			Pattern: "POST " + proto.TelemetryPath,
			Handler: func(w http.ResponseWriter, r *http.Request) error {
				return receive(s, resolver, w, r)
			},
		},
	}
}
