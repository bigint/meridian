package api

import (
	"net/http"
	"testing"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store/storetest"
)

func TestDeployIsRecordedOrNotMade(t *testing.T) {
	a := newTestAPI(t)
	settings := service.DefaultSettings(service.SourceKindRepo)
	repo, branch := "acme/shop", "main"
	settings.Source.Repo, settings.Source.Branch = &repo, &branch
	id := storetest.Service(t, a.Store, "shop", settings)
	storetest.Exec(t, a.Store, "UPDATE services SET last_head = 'a' WHERE id = $1", id)
	path := "/api/services/" + id.String() + "/redeploy"
	deployments := func() int64 {
		return storetest.One[int64](t, a.Store, "SELECT count(*) FROM deployments")
	}
	if w := a.do(t, http.MethodPost, path, nil, nil); w.Code != http.StatusCreated {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	recorded := storetest.One[int64](t, a.Store,
		"SELECT count(*) FROM audit_log WHERE action = 'service.redeploy' AND target_id = $1", id)
	if deployments() != 1 || recorded != 1 {
		t.Fatalf("%d deployments, %d records", deployments(), recorded)
	}
	storetest.Exec(t, a.Store, "UPDATE deployments SET status = 'cancelled'")
	storetest.Exec(t, a.Store, "ALTER TABLE audit_log ADD CHECK (action <> 'service.redeploy') NOT VALID")
	if w := a.do(t, http.MethodPost, path, nil, nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	if n := deployments(); n != 1 {
		t.Fatalf("%d deployments: one was made without its record", n)
	}
}
