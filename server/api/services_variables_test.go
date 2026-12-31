package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store/storetest"
)

func TestVariablesSaveRefusesStale(t *testing.T) {
	a := newTestAPI(t)
	id := storetest.Service(t, a.Store, "shop", service.DefaultSettings(service.SourceKindImage))
	path := "/api/services/" + id.String() + "/variables"
	read := func() model.Variables {
		t.Helper()
		var vars model.Variables
		if w := a.do(t, http.MethodGet, path, nil, &vars); w.Code != http.StatusOK {
			t.Fatalf("read: %d %s", w.Code, w.Body)
		}
		return vars
	}
	save := func(vars model.StringMap, version string) (int, string) {
		t.Helper()
		w := a.do(t, http.MethodPut, path, model.Variables{Vars: vars, Version: version}, nil)
		return w.Code, w.Body.String()
	}

	first := read()
	if first.Version == "" {
		t.Fatal("no version")
	}
	if code, body := save(model.StringMap{"A": "1"}, first.Version); code != http.StatusNoContent {
		t.Fatalf("a save of what was read: %d %s", code, body)
	}
	// Another page still has the first version.
	code, body := save(model.StringMap{"B": "2"}, first.Version)
	if code != http.StatusConflict || !strings.Contains(body, "changed since") {
		t.Fatalf("a stale save: %d %s", code, body)
	}
	if code, _ := save(model.StringMap{"B": "2"}, ""); code != http.StatusConflict {
		t.Fatalf("a save without a version: %d", code)
	}
	second := read()
	if len(second.Vars) != 1 || second.Vars["A"] != "1" || second.Version == first.Version {
		t.Fatalf("after the stale save: %v", second)
	}
	// Saved as they are: nothing is lost, whatever was read.
	if code, _ := save(model.StringMap{"A": "1"}, first.Version); code != http.StatusNoContent {
		t.Fatalf("a save that changes nothing: %d", code)
	}

	// The same values get another version once saved again: it can't tell what they are.
	if code, _ := save(model.StringMap{}, second.Version); code != http.StatusNoContent {
		t.Fatal("clear them")
	}
	if code, _ := save(model.StringMap{"A": "1"}, read().Version); code != http.StatusNoContent {
		t.Fatal("set them again")
	}
	if read().Version == second.Version {
		t.Fatal("the version follows the values")
	}
}
