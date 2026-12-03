package join

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// A server joins over HTTP, then reads its desired state with the agent
// token it got; the same join line answers 410 the second time.
func TestJoinThenDesired(t *testing.T) {
	st := storetest.NewMigrated(t)
	h := &Handler{Store: st, Now: func() time.Time { return now }}
	body := `{"token":"` + token(t, st, "node") + `","hostname":"n1","machine_id":"m1","public_ip":"203.0.113.1","wg_public_key":"k"}`
	post := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeJoin(w, httptest.NewRequest("POST", "/agent/join", strings.NewReader(body)))
		return w
	}
	w := post()
	if w.Code != 200 {
		t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	var res nodeapi.JoinResult
	json.Unmarshal(w.Body.Bytes(), &res)
	if w := post(); w.Code != 410 {
		t.Fatalf("second join: %d", w.Code)
	}

	get := func(auth, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/agent/desired", nil)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		h.ServeDesired(w, r)
		return w
	}
	if w := get("", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	w = get(res.AgentToken, "")
	var d nodeapi.Desired
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || w.Code != 200 {
		t.Fatalf("desired: %d %s", w.Code, w.Body)
	}
	if d.Mesh.Address != "10.210.0.1/16" || d.Mesh.Subnet != "10.211.1.0/24" || d.Revision == "" || w.Header().Get("ETag") != `"`+d.Revision+`"` {
		t.Fatalf("desired = %+v, etag %q", d, w.Header().Get("ETag"))
	}
	if w := get(res.AgentToken, `"`+d.Revision+`"`); w.Code != http.StatusNotModified {
		t.Fatalf("same revision: %d", w.Code)
	}
}
