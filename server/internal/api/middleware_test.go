package api

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/store"
)

func TestHostCheck(t *testing.T) {
	s := newServer(t)
	for host, want := range map[string]int{
		"evil.example":     403,
		"MERIDIAN.test":    200,
		"meridian.test:80": 200,
	} {
		r := httptest.NewRequest("GET", "/api/first_run", nil)
		r.Host = host
		if w := s.serve(r); w.Code != want {
			t.Errorf("Host %q: %d, want %d", host, w.Code, want)
		}
	}
	r := httptest.NewRequest("GET", "/anything", nil)
	r.Host = "evil.example"
	if w := s.serve(r); w.Code != 403 {
		t.Errorf("web path with a foreign host: %d, want 403", w.Code)
	}
	r = httptest.NewRequest("GET", "/up", nil)
	r.Host = "10.0.0.5"
	if w := s.serve(r); w.Code != 200 {
		t.Errorf("/up with Host 10.0.0.5: %d, want 200", w.Code)
	}
	r = httptest.NewRequest("HEAD", "/up", nil)
	r.Host = "10.0.0.5"
	if w := s.serve(r); w.Code != 200 {
		t.Errorf("HEAD /up with Host 10.0.0.5: %d, want 200", w.Code)
	}
}

// Only GET and HEAD on /up skip the host check: any other method falls
// through to the web server, which must not answer for a foreign host.
func TestUpExemptionIsOnlyForGetAndHead(t *testing.T) {
	s := newServer(t)
	r := httptest.NewRequest("POST", "/up", strings.NewReader(`{}`))
	r.Host = "evil.example"
	if w := s.serve(r); w.Code != 403 {
		t.Errorf("POST /up with Host evil.example: %d %q, want 403", w.Code, w.Body)
	}

	https := newServerAt(t, "https://meridian.test")
	r = httptest.NewRequest("POST", "/up", nil)
	r.Host = "meridian.test"
	r.Header.Set("X-Forwarded-Proto", "http")
	if w := https.serve(r); w.Code != 301 {
		t.Errorf("POST /up over http: %d, want the redirect to https", w.Code)
	}
}

// Paths that look like the session API but aren't spelled /api/ must never
// reach an API handler without an Origin.
func TestPathTricksNeverReachTheAPI(t *testing.T) {
	s := signedUp(t)
	for _, path := range []string{"//api/session", "/api%2Fsession", "/API/session"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(credentials(testPassword)))
		r.Host = "meridian.test"
		r.Header.Set("Content-Type", "application/json")
		w := s.serve(r)
		if w.Code == 204 || w.Code == 401 {
			t.Errorf("POST %s with no Origin reached the API: %d %q", path, w.Code, w.Body)
		}
		if w.Header().Get("Set-Cookie") != "" {
			t.Errorf("POST %s set a cookie", path)
		}
	}
}

// The internal token stands in for the Host and Origin checks; it signs no
// one in.
func TestInternalTokenAuthorizesNothing(t *testing.T) {
	s := signedUp(t)
	r := httptest.NewRequest("GET", "/api/session", nil)
	r.Host = "127.0.0.1:3000"
	r.Header.Set(InternalHeader, testToken)
	if w := s.serve(r); w.Code != 401 {
		t.Errorf("token and no cookie: %d %q, want 401", w.Code, w.Body)
	}
}

func TestNoSniffOnEveryResponse(t *testing.T) {
	s := newServer(t)
	for _, tc := range []struct{ method, path, host string }{
		{"GET", "/api/first_run", "meridian.test"},
		{"GET", "/api/nope", "meridian.test"},
		{"GET", "/up", "meridian.test"},
		{"GET", "/some/page", "meridian.test"},
		{"GET", "/some/page", "evil.example"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = tc.host
		w := s.serve(r)
		if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s %s (Host %s): %d X-Content-Type-Options=%q", tc.method, tc.path, tc.host, w.Code, got)
		}
	}
}

func TestBodyCapIsOnlyForTheAPI(t *testing.T) {
	s := newServer(t)
	d := s.deps
	d.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		io.WriteString(w, strconv.FormatInt(n, 10))
	})
	h := NewHandler(d)

	const size = 2 << 20
	r := httptest.NewRequest("POST", "/some/page", bytes.NewReader(make([]byte, size)))
	r.Host = "meridian.test"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != strconv.Itoa(size) {
		t.Errorf("2 MiB POST to a web path: %d %q, want it whole", w.Code, w.Body)
	}

	body := `{"email_address":"` + strings.Repeat("a", size) + `"}`
	r = httptest.NewRequest("POST", "/api/session", strings.NewReader(body))
	r.Host = "meridian.test"
	r.Header.Set("Origin", "http://meridian.test")
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Errorf("2 MiB POST to the API: %d, want 400", w.Code)
	}
}

func TestInternalCallsSkipHostCheck(t *testing.T) {
	s := newServer(t)
	for token, want := range map[string]int{testToken: 200, "wrong": 403, "": 403} {
		r := httptest.NewRequest("GET", "/api/first_run", nil)
		r.Host = "127.0.0.1:3000"
		if token != "" {
			r.Header.Set(InternalHeader, token)
		}
		if w := s.serve(r); w.Code != want {
			t.Errorf("token %q: %d, want %d", token, w.Code, want)
		}
	}
}

func TestHTTPSRedirectAndHSTS(t *testing.T) {
	s := newServerAt(t, "https://meridian.test")
	get := func(path, proto string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "meridian.test"
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		return s.serve(r)
	}

	w := get("/api/first_run?a=1", "http")
	if w.Code != 301 || w.Header().Get("Location") != "https://meridian.test/api/first_run?a=1" {
		t.Errorf("http: %d Location=%q", w.Code, w.Header().Get("Location"))
	}
	const hsts = "max-age=63072000; includeSubDomains"
	for _, proto := range []string{"https", ""} {
		w = get("/api/first_run", proto)
		if w.Code != 200 || w.Header().Get("Strict-Transport-Security") != hsts {
			t.Errorf("proto %q: %d HSTS=%q", proto, w.Code, w.Header().Get("Strict-Transport-Security"))
		}
	}
	if w = get("/up", "http"); w.Code != 200 {
		t.Errorf("/up over http: %d, want 200", w.Code)
	}

	plain := newServer(t)
	r := httptest.NewRequest("GET", "/api/first_run", nil)
	r.Host = "meridian.test"
	r.Header.Set("X-Forwarded-Proto", "http")
	w = plain.serve(r)
	if w.Code != 200 || w.Header().Get("Strict-Transport-Security") != "" {
		t.Errorf("http URL: %d HSTS=%q", w.Code, w.Header().Get("Strict-Transport-Security"))
	}
}

func TestChangesNeedOriginOrInternalToken(t *testing.T) {
	s := newServer(t)
	post := func(origin, token string) int {
		r := httptest.NewRequest("POST", "/api/session", strings.NewReader(`{}`))
		r.Host = "meridian.test"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if token != "" {
			r.Header.Set(InternalHeader, token)
		}
		return s.serve(r).Code
	}
	if c := post("http://evil.example", ""); c != 403 {
		t.Errorf("foreign origin: %d", c)
	}
	if c := post("", ""); c != 403 {
		t.Errorf("no origin: %d", c)
	}
	if c := post("", testToken); c != 401 {
		t.Errorf("internal token: %d, want it let through (401 for empty credentials)", c)
	}
	if c := post("", "wrong"); c != 403 {
		t.Errorf("wrong token: %d", c)
	}
	if c := post("http://meridian.test", ""); c != 401 {
		t.Errorf("right origin: %d", c)
	}

	r := httptest.NewRequest("GET", "/api/first_run", nil)
	r.Host = "meridian.test"
	if w := s.serve(r); w.Code != 200 {
		t.Errorf("GET without origin: %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/some/page", nil)
	r.Host = "meridian.test"
	if w := s.serve(r); w.Body.String() != "web" {
		t.Errorf("POST to a web path is not this middleware's business: %d %q", w.Code, w.Body)
	}
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct{ remote, xff, want string }{
		{"127.0.0.1:5000", "203.0.113.9, 10.0.0.2", "203.0.113.9"},
		{"127.0.0.1:5000", "198.51.100.1, 203.0.113.9", "203.0.113.9"},
		{"192.0.2.7:5000", "", "192.0.2.7"},
		{"192.0.2.7:5000", "198.51.100.1", "192.0.2.7"},
		{"127.0.0.1:5000", "", "127.0.0.1"},
		{"127.0.0.1:5000", "garbage, 203.0.113.9", "203.0.113.9"},
		// Every hop private: the furthest one.
		{"127.0.0.1:5000", "192.168.1.20, 10.0.0.2", "192.168.1.20"},
		{"127.0.0.1:5000", "garbage, 192.168.1.20", "192.168.1.20"},
		// An IPv4-mapped IPv6 address is its IPv4 form.
		{"127.0.0.1:5000", "::ffff:203.0.113.9", "203.0.113.9"},
		{"[::ffff:203.0.113.9]:5000", "", "203.0.113.9"},
		{"[::ffff:127.0.0.1]:5000", "", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := clientIP(r); got != tc.want {
			t.Errorf("remote %s, XFF %q: %q, want %q", tc.remote, tc.xff, got, tc.want)
		}
	}
}

const notSignedIn = `{"error":"Not signed in."}`

// cookieFor signs in and returns the session cookie's value.
func cookieFor(t *testing.T, s *testServer) string {
	t.Helper()
	w := s.do("POST", "/api/session", credentials(testPassword), "")
	if w.Code != 204 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	return sessionCookie(t, w).Value
}

// allowlist is the test's own copy of the allowlist: the routes that answer without a session.
var allowlist = map[string]bool{
	"GET /up": true, "HEAD /up": true,
	"GET /api/session": true, "POST /api/session": true, "DELETE /api/session": true,
	"GET /api/first_run": true, "POST /api/first_run": true,
}

// Every route in the OpenAPI document is closed to a signed-out caller unless
// it is on the allowlist. Routes added later are covered without a change.
func TestEveryRouteButTheAllowlistNeedsASession(t *testing.T) {
	spec, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := signedUp(t)
	var path string
	var checked int
	for _, line := range strings.Split(string(spec), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "  /"):
			path = strings.TrimSuffix(trimmed, ":")
		case strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") && path != "":
			method := strings.ToUpper(strings.TrimSuffix(trimmed, ":"))
			switch method {
			case "GET", "POST", "PUT", "PATCH", "DELETE":
			default:
				continue
			}
			url := regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(path, "1")
			w := s.do(method, url, "", "")
			checked++
			closed := w.Code == 401 && w.Body.String() == notSignedIn
			if public := allowlist[method+" "+path]; public && closed {
				t.Errorf("%s %s is public but answered %q", method, path, w.Body)
			} else if !public && !closed {
				t.Errorf("%s %s signed out: %d %q, want 401 %s", method, path, w.Code, w.Body, notSignedIn)
			}
		}
	}
	if checked < len(allowlist)-1 {
		t.Errorf("only %d routes checked; is the spec parsed right?", checked)
	}
}

func TestUnknownAPIPathNeedsASession(t *testing.T) {
	s := signedUp(t)
	w := s.do("GET", "/api/nope", "", "")
	if w.Code != 401 || w.Body.String() != notSignedIn {
		t.Errorf("signed out: %d %q, want 401 %s", w.Code, w.Body, notSignedIn)
	}
	if w := s.do("GET", "/api/nope", "", cookieFor(t, s)); w.Code != 404 {
		t.Errorf("signed in: %d, want 404", w.Code)
	}
}

func TestInternalTokenIsNotAuthentication(t *testing.T) {
	s := signedUp(t)
	r := httptest.NewRequest("GET", "/api/nope", nil)
	r.Host = "127.0.0.1:3000"
	r.Header.Set(InternalHeader, testToken)
	if w := s.serve(r); w.Code != 401 || w.Body.String() != notSignedIn {
		t.Errorf("token and no cookie: %d %q, want 401 %s", w.Code, w.Body, notSignedIn)
	}
}

func TestTamperedOrExpiredCookieIsSignedOut(t *testing.T) {
	s := signedUp(t)
	idle := s.deps.Signer.Sign(1) // the first-run session
	past := store.Time{Time: time.Now().Add(-14*24*time.Hour - time.Second)}
	err := s.deps.Store.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE sessions SET updated_at = ? WHERE id = 1", past)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, cookie := range map[string]string{
		"garbage":       "garbage",
		"rails style":   "abc--def",
		"deleted":       s.deps.Signer.Sign(9999),
		"idle too long": idle,
	} {
		if w := s.do("GET", "/api/nope", "", cookie); w.Code != 401 || w.Body.String() != notSignedIn {
			t.Errorf("%s: %d %q, want 401", name, w.Code, w.Body)
		}
	}
}

func TestAuthenticatePutsUserAndSessionInContext(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	var called bool
	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		user, ok := UserFrom(r.Context())
		if !ok || user.EmailAddress != testEmail || user.Name != "Ada" {
			t.Errorf("UserFrom: %+v, %v", user, ok)
		}
		sess, ok := SessionFrom(r.Context())
		if !ok || sess.ID == 0 || sess.UserID != user.ID {
			t.Errorf("SessionFrom: %+v, %v", sess, ok)
		}
	})
	r := httptest.NewRequest("GET", "/api/anything", nil)
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: cookie})
	w := httptest.NewRecorder()
	s.deps.authenticate(stub).ServeHTTP(w, r)
	if !called {
		t.Errorf("stub not called: %d %q", w.Code, w.Body)
	}
	if _, ok := UserFrom(context.Background()); ok {
		t.Error("UserFrom on a bare context is ok")
	}
}

func TestPublicRoutesAnswerWithoutASession(t *testing.T) {
	s := signedUp(t)
	if w := s.do("GET", "/up", "", ""); w.Code != 200 {
		t.Errorf("GET /up: %d", w.Code)
	}
	if w := s.do("GET", "/api/first_run", "", ""); w.Code != 200 {
		t.Errorf("GET /api/first_run: %d", w.Code)
	}
	if w := s.do("GET", "/api/session", "", ""); w.Code != 401 || w.Body.Len() != 0 {
		t.Errorf("GET /api/session: %d %q, want 401 and no body", w.Code, w.Body)
	}
	w := s.do("POST", "/api/session", credentials("wrong password!"), "")
	if w.Code != 401 || !strings.Contains(w.Body.String(), "Try another email address or password.") {
		t.Errorf("POST /api/session: %d %q", w.Code, w.Body)
	}
	if w := s.do("DELETE", "/api/session", "", ""); w.Code != 204 {
		t.Errorf("DELETE /api/session: %d", w.Code)
	}
}

func TestRequestIDIsLoggedAndReturned(t *testing.T) {
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	s := newServer(t)
	get := func(id string) string {
		s.logs.Reset()
		r := httptest.NewRequest("GET", "/api/first_run", nil)
		r.Host = "meridian.test"
		if id != "" {
			r.Header.Set("X-Request-Id", id)
		}
		return s.serve(r).Header().Get("X-Request-Id")
	}
	if got := get("abc-123"); got != "abc-123" || !strings.Contains(s.logs.String(), "request_id=abc-123") {
		t.Errorf("own id: header %q, log %q", got, s.logs)
	}
	for _, id := range []string{"has spaces", "", strings.Repeat("a", 256)} {
		got := get(id)
		if !hex32.MatchString(got) || !strings.Contains(s.logs.String(), "request_id="+got) {
			t.Errorf("id %q: header %q, log %q", id, got, s.logs)
		}
	}

	// The web server sees the same ID.
	d := s.deps
	var seen string
	d.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Get("X-Request-Id") })
	r := httptest.NewRequest("GET", "/page", nil)
	r.Host = "meridian.test"
	w := httptest.NewRecorder()
	NewHandler(d).ServeHTTP(w, r)
	if seen == "" || seen != w.Header().Get("X-Request-Id") {
		t.Errorf("web saw %q, response carried %q", seen, w.Header().Get("X-Request-Id"))
	}
}

// A 500's log line names the request it answered.
func TestAFailedRequestIsLoggedWithItsID(t *testing.T) {
	s := newServer(t)
	w := s.do("POST", "/api/first_run", firstRunBody(), "")
	cookie := sessionCookie(t, w).Value
	if err := s.deps.Store.Close(); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, path, cookie, id, msg string }{
		{"a handler", "/api/first_run", "", "failed-handler", `msg="request failed"`},
		{"resuming the session", "/api/settings", cookie, "failed-resume", `msg="resume session failed"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.logs.Reset()
			r := httptest.NewRequest("GET", c.path, nil)
			r.Host = "meridian.test"
			r.Header.Set("X-Request-Id", c.id)
			if c.cookie != "" {
				r.AddCookie(&http.Cookie{Name: SessionCookie, Value: c.cookie})
			}
			if w := s.serve(r); w.Code != 500 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			for _, line := range strings.Split(s.logs.String(), "\n") {
				if strings.Contains(line, c.msg) {
					if !strings.Contains(line, "request_id="+c.id) {
						t.Errorf("no request_id in %q", line)
					}
					return
				}
			}
			t.Errorf("no %s line in %q", c.msg, s.logs)
		})
	}
}

func TestUpIsNotLogged(t *testing.T) {
	s := newServer(t)
	s.do("GET", "/up", "", "")
	s.do("HEAD", "/up", "", "")
	if s.logs.Len() != 0 {
		t.Errorf("health checks were logged: %q", s.logs)
	}
	s.do("POST", "/up", "", "")
	if !strings.Contains(s.logs.String(), "path=/up") {
		t.Errorf("POST /up not logged: %q", s.logs)
	}
}

// Agents authenticate with a token and carry no session cookie, so they may
// reach Meridian under any name (host.docker.internal in the lab, an
// internal hostname over a VPN). Only their endpoints skip the check: the
// snapshot, the live line, and the node's desired state and reports.
func TestAgentEndpointsSkipHostCheck(t *testing.T) {
	s := newServer(t)
	for _, tc := range []struct {
		method, path string
		skips        bool
	}{
		{"POST", "/agent/snapshots", true},
		{"GET", "/cable", true},
		{"GET", "/agent/desired", true},
		{"POST", "/agent/reports", true},
		{"GET", "/agent/snapshots", false},
		{"POST", "/agent/desired", false},
		{"GET", "/agent/reports", false},
		{"HEAD", "/agent/desired", false},
		{"GET", "/agent/desired/x", false},
		{"GET", "/agent/other", false},
		{"POST", "/cable", false},
		{"GET", "/api/first_run", false},
		{"GET", "/live", false},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = "host.docker.internal:3000"
		got := s.serve(r).Code
		if tc.skips && got == 403 {
			t.Errorf("%s %s with Host host.docker.internal: 403, want it past the host check", tc.method, tc.path)
		}
		if !tc.skips && got != 403 {
			t.Errorf("%s %s with Host host.docker.internal: %d, want 403", tc.method, tc.path, got)
		}
	}
}

// The node endpoints reach their handlers under any host name, with no
// session and no Origin, and only by their own method.
func TestNodeEndpointsRouted(t *testing.T) {
	s := newServer(t)
	s.deps.Desired = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "desired") })
	s.deps.Reports = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, "reports")
	})
	s.handler = NewHandler(s.deps)
	for _, tc := range []struct {
		method, path, want string
		code               int
	}{
		{"GET", "/agent/desired", "desired", 200},
		{"POST", "/agent/reports", "reports", 202},
		{"POST", "/agent/desired", "", 403},
		{"GET", "/agent/reports", "", 403},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		r.Host = "10.0.0.5:3000"
		r.Header.Set("Origin", "https://evil.example")
		w := s.serve(r)
		if w.Code != tc.code || tc.want != "" && w.Body.String() != tc.want {
			t.Errorf("%s %s: %d %q, want %d %q", tc.method, tc.path, w.Code, w.Body, tc.code, tc.want)
		}
	}
}
