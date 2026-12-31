package deploy_test

import (
	"context"
	"testing"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store/storetest"
)

// Images on a builder that was removed are gone with it: they will never be marked pruned, so
// they mustn't keep their deployments for ever.
func TestTrimPastRemovedBuilder(t *testing.T) {
	st := storetest.Open(t)
	settings := service.DefaultSettings(service.SourceKindRepo)
	id := storetest.Service(t, st, "shop", settings)
	builder := storetest.Node(t, st, "builder")
	storetest.Exec(t, st,
		`INSERT INTO deployments (service_id, kind, image, settings, variables, status, created_at, builder_id)
         SELECT $1, 'manual', 'shop@sha256:1', $2, decode(repeat('00', 28), 'hex'), 'failed', now(), $3
         FROM generate_series(1, 103)`, id, settings, builder)
	trim := func(want int64) {
		t.Helper()
		gone, err := deploy.Trim(context.Background(), st)
		if err != nil || gone != want {
			t.Fatalf("trimmed %d (%v), not %d", gone, err, want)
		}
	}
	trim(0)
	storetest.Exec(t, st, "UPDATE servers SET deleted_at = now(), node_index = NULL WHERE id = $1", builder)
	trim(3)
}
