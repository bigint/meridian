package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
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
		// Every hop private: the furthest one, as Rails does.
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
