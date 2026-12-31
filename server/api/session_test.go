package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/store/storetest"
)

func (a *testAPI) signIn(t *testing.T, forwardedFor string, password string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/session",
		strings.NewReader(`{"email_address":"`+testEmail+`","password":"`+password+`"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", forwardedFor)
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, r)
	return w
}

func TestFailedSignInsMustWait(t *testing.T) {
	a := newTestAPI(t)
	const attacker = "10.1.1.1, 203.0.114.7"
	for i := range 5 {
		if w := a.signIn(t, attacker, "a wrong password"); w.Code != http.StatusUnauthorized {
			t.Fatalf("try %d answered %d", i+1, w.Code)
		}
	}
	// Even the right one: the answer must not tell a guess was right.
	w := a.signIn(t, "198.51.101.250, 203.0.114.7", testPassword)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("answered %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if w := a.signIn(t, "198.51.101.9", testPassword); w.Code != http.StatusNoContent {
		t.Fatalf("the owner, elsewhere, got %d %s", w.Code, w.Body)
	}
}

func TestClientAddress(t *testing.T) {
	for _, c := range []struct{ remote, forwarded, cloudflare, want string }{
		// Behind a proxy: the entry it added, whatever the client claimed before it.
		{"172.17.0.1:40000", "198.51.101.1, 203.0.114.7", "", "203.0.114.7"},
		{"172.17.0.1:40000", "203.0.114.7", "198.51.101.1", "203.0.114.7"},
		// Cloudflare in front of the proxy.
		{"172.17.0.1:40000", "203.0.114.7, 172.70.1.1", "203.0.114.7", "203.0.114.7"},
		{"172.17.0.1:40000", "172.70.1.1", "", ""},
		// Nobody says, or it is an address many may share.
		{"172.17.0.1:40000", "", "", ""},
		{"172.17.0.1:40000", "203.0.114.7, 127.0.0.1", "", ""},
		{"172.17.0.1:40000", "192.168.1.5", "", ""},
		{"172.17.0.1:40000", "nonsense", "", ""},
		{"203.0.114.7:40000", "", "", "203.0.114.7"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/session", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if c.cloudflare != "" {
			r.Header.Set("Cf-Connecting-Ip", c.cloudflare)
		}
		want := netip.Addr{}
		if c.want != "" {
			want = netip.MustParseAddr(c.want)
		}
		if got := clientAddress(r); got != want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

// What can't be recorded doesn't happen.
func TestSignInIsRecordedOrRefused(t *testing.T) {
	a := newTestAPI(t)
	storetest.Exec(t, a.Store, "ALTER TABLE audit_log ADD CHECK (action <> 'session.sign_in')")
	before := storetest.One[int64](t, a.Store, "SELECT count(*) FROM sessions")
	if w := a.signIn(t, "", testPassword); w.Code != http.StatusInternalServerError {
		t.Fatalf("answered %d", w.Code)
	}
	if after := storetest.One[int64](t, a.Store, "SELECT count(*) FROM sessions"); after != before {
		t.Fatal("a session started without its record")
	}
}
