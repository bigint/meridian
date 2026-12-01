package api

import (
	"net/http/httptest"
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
