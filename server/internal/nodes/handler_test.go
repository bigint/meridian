package nodes

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// web is one node project with app "web" on server "s1", which reads a
// secret, released at v1.
func (f *fixture) web() (project, server, app int64) {
	project = f.project("acme", "nodes")
	server = f.server("s1")
	app = f.app(project, "web", map[int64]string{server: "s1"})
	f.secret(project, "SECRET", secretValue)
	f.release(app, "v1")
	return project, server, app
}

func TestDesiredRefusesFleetAndUnboundTokens(t *testing.T) {
	f := newFixture(t)
	_, server, _ := f.web()

	revoked := f.token(server, false)
	f.revoke(revoked)
	for name, token := range map[string]string{
		"fleet":   f.token(server, true),
		"unbound": f.token(0, false),
		"revoked": revoked,
	} {
		w := f.getDesired(token)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s token: %d, want 403", name, w.Code)
		}
		body := w.Body.String()
		if strings.Contains(body, secretValue) || strings.Contains(body, token) {
			t.Errorf("%s token: body %q carries a secret", name, body)
		}
	}

	// The bound one reads it, secret and all.
	w := f.getDesired(f.token(server, false))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), secretValue) {
		t.Fatalf("bound token: %d %s", w.Code, w.Body)
	}
	if strings.Contains(f.logs.String(), secretValue) {
		t.Errorf("logs carry the secret: %s", f.logs)
	}
}

func TestDesiredUnknownTokenIs401(t *testing.T) {
	f := newFixture(t)
	f.web()
	for _, token := range []string{"", "meridian_nope"} {
		if w := f.getDesired(token); w.Code != http.StatusUnauthorized {
			t.Errorf("token %q: %d, want 401", token, w.Code)
		}
		if w := f.postReport(token); w.Code != http.StatusUnauthorized {
			t.Errorf("reports, token %q: %d, want 401", token, w.Code)
		}
	}
}

func TestReportsRefusesFleetAndUnboundTokens(t *testing.T) {
	f := newFixture(t)
	project, server, _ := f.web()
	for name, token := range map[string]string{"fleet": f.token(server, true), "unbound": f.token(0, false)} {
		w := f.postReport(token, nodeapi.UnitReport{Key: "web", Project: project, Version: "v1", Status: nodeapi.StatusSucceeded})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s token: %d, want 403", name, w.Code)
		}
	}
	if got := f.reports(server); len(got) != 0 {
		t.Errorf("reports stored: %+v", got)
	}
}

func TestDesiredETag304(t *testing.T) {
	f := newFixture(t)
	_, server, _ := f.web()
	token := f.token(server, false)

	w := f.getDesired(token)
	var d nodeapi.Desired
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Revision == "" || len(d.Units) != 1 {
		t.Fatalf("desired: %+v", d)
	}
	etag := w.Header().Get("ETag")
	if etag != `"`+d.Revision+`"` {
		t.Fatalf("ETag %q, want the quoted revision %q", etag, d.Revision)
	}
	for _, match := range []string{etag, d.Revision, `"other", ` + etag, `W/` + etag} {
		w := f.getDesired(token, "If-None-Match", match)
		if w.Code != http.StatusNotModified {
			t.Errorf("If-None-Match %s: %d, want 304", match, w.Code)
		}
		if w.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: body %q, want none", match, w.Body)
		}
		if w.Header().Get("ETag") != etag {
			t.Errorf("If-None-Match %s: ETag %q", match, w.Header().Get("ETag"))
		}
	}
	if w := f.getDesired(token, "If-None-Match", `"stale"`); w.Code != http.StatusOK {
		t.Errorf("stale If-None-Match: %d, want 200", w.Code)
	}
}

func TestDesiredNoStore(t *testing.T) {
	f := newFixture(t)
	_, server, _ := f.web()
	w := f.getDesired(f.token(server, false))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type %q", got)
	}
}

func TestDesiredRateLimit(t *testing.T) {
	f := newFixture(t)
	_, server, _ := f.web()
	token, other := f.token(server, false), f.token(server, false)
	for i := 0; i < PerMinute; i++ {
		if w := f.getDesired(token); w.Code != http.StatusOK {
			t.Fatalf("request %d: %d", i+1, w.Code)
		}
	}
	w := f.getDesired(token)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("request %d: %d Retry-After %q, want 429 and 60", PerMinute+1, w.Code, w.Header().Get("Retry-After"))
	}
	if w := f.getDesired(other); w.Code != http.StatusOK {
		t.Errorf("another token: %d, want 200", w.Code)
	}
	// Reports count apart from reads.
	if w := f.postReport(token); w.Code != http.StatusAccepted {
		t.Errorf("reports after reads: %d, want 202", w.Code)
	}
	f.now = f.now.Add(RateWindow)
	if w := f.getDesired(token); w.Code != http.StatusOK {
		t.Errorf("next window: %d, want 200", w.Code)
	}
}

func TestReportsRateLimit(t *testing.T) {
	f := newFixture(t)
	_, server, _ := f.web()
	token := f.token(server, false)
	for i := 0; i < PerMinute; i++ {
		if w := f.postReport(token); w.Code != http.StatusAccepted {
			t.Fatalf("report %d: %d", i+1, w.Code)
		}
	}
	if w := f.postReport(token); w.Code != http.StatusTooManyRequests {
		t.Fatalf("report %d: %d, want 429", PerMinute+1, w.Code)
	}
}

func TestReportsUpsertAndRemovedDeletes(t *testing.T) {
	f := newFixture(t)
	project, server, _ := f.web()
	token := f.token(server, false)

	f.mustReport(token, nodeapi.UnitReport{Key: "web", Project: project, Version: "v1", Fingerprint: "fp1", Status: nodeapi.StatusApplying})
	f.mustReport(token, nodeapi.UnitReport{Key: "web", Project: project, Version: "v1", Fingerprint: "fp1", Status: nodeapi.StatusFailed, Error: "pull failed"})
	got := f.reports(server)
	if len(got) != 1 || got[0].Status != nodeapi.StatusFailed || got[0].Error.String != "pull failed" || got[0].Fingerprint != "fp1" || got[0].ProjectID != project {
		t.Fatalf("reports: %+v", got)
	}
	if f.changed == 0 {
		t.Error("pages weren't told to refresh")
	}

	f.mustReport(token, nodeapi.UnitReport{Key: "web", Project: project, Version: "v1", Status: nodeapi.StatusRemoved})
	if got := f.reports(server); len(got) != 0 {
		t.Fatalf("removed report kept the row: %+v", got)
	}
	if strings.Contains(f.logs.String(), "pull failed") {
		t.Errorf("logs carry a report's error: %s", f.logs)
	}
}

func TestReportsRejectsBadStatusAndBigBody(t *testing.T) {
	f := newFixture(t)
	project, server, _ := f.web()
	token := f.token(server, false)

	ok := nodeapi.UnitReport{Key: "web", Project: project, Version: "v1", Status: nodeapi.StatusSucceeded}
	bad := map[string]nodeapi.UnitReport{}
	r := ok
	r.Status = "done"
	bad["status"] = r
	r = ok
	r.Key = strings.Repeat("k", 101)
	bad["long key"] = r
	r = ok
	r.Key = ""
	bad["no key"] = r
	r = ok
	r.Error = strings.Repeat("e", nodeapi.MaxErrorBytes+1)
	bad["long error"] = r
	r = ok
	r.Project = 0
	bad["no project"] = r
	for name, u := range bad {
		if w := f.postReport(token, ok, u); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, w.Code)
		}
	}
	if w := f.postReportBody(token, strings.NewReader("{nope")); w.Code != http.StatusBadRequest {
		t.Errorf("not JSON: %d, want 400", w.Code)
	}
	if got := f.reports(server); len(got) != 0 {
		t.Errorf("a bad report stored rows: %+v", got)
	}

	big := `{"units":[],"pad":"` + strings.Repeat("x", MaxReportBytes) + `"}`
	if w := f.postReportBody(token, bytes.NewBufferString(big)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("over 256 KiB: %d, want 413", w.Code)
	}
	// Without a Content-Length too.
	if w := f.postReportBody(token, io.MultiReader(strings.NewReader(big))); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("over 256 KiB, read: %d, want 413", w.Code)
	}

	edge := ok
	edge.Key = strings.Repeat("k", 100)
	edge.Error = strings.Repeat("e", nodeapi.MaxErrorBytes)
	edge.Status = nodeapi.StatusFailed
	if w := f.postReport(token, edge); w.Code != http.StatusAccepted {
		t.Errorf("at the limits: %d %s, want 202", w.Code, w.Body)
	}
}
