package web

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/api"
	"github.com/bigint/meridian/server/internal/config"
)

// upstream is a stub Next.js server that remembers the last request it saw.
func upstream(t *testing.T) (*url.URL, *http.Request) {
	t.Helper()
	seen := &http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = *r.Clone(r.Context())
		io.WriteString(w, "from upstream")
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, seen
}

func ready() bool { return true }

func TestProxyForwards(t *testing.T) {
	target, seen := upstream(t)
	h := Proxy(target, ready, false, nil)

	r := httptest.NewRequest("GET", "http://meridian.example.com/apps/3?tab=logs", nil)
	r.RemoteAddr = "198.51.100.9:52000"
	r.Header.Set("Cookie", "session_id=abc")
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusOK || w.Body.String() != "from upstream" {
		t.Fatalf("answer = %d %q", w.Code, w.Body.String())
	}
	if seen.URL.Path != "/apps/3" || seen.URL.RawQuery != "tab=logs" {
		t.Fatalf("upstream saw %s?%s", seen.URL.Path, seen.URL.RawQuery)
	}
	if got := seen.Header.Get("Cookie"); got != "session_id=abc" {
		t.Fatalf("Cookie = %q", got)
	}
	if got := seen.Header.Get("X-Forwarded-For"); got != "203.0.113.7, 198.51.100.9" {
		t.Fatalf("X-Forwarded-For = %q", got)
	}
}

func TestProxySetsForwardedHostAndProto(t *testing.T) {
	cases := []struct {
		name  string
		https bool
		proto string // incoming X-Forwarded-Proto
		want  string
	}{
		{"http URL", false, "", "http"},
		{"https URL", true, "", "https"},
		{"incoming header wins", true, "http", "http"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target, seen := upstream(t)
			r := httptest.NewRequest("GET", "http://meridian.example.com/", nil)
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			Proxy(target, ready, c.https, nil).ServeHTTP(httptest.NewRecorder(), r)

			if seen.Host != "meridian.example.com" {
				t.Errorf("Host = %q", seen.Host)
			}
			if got := seen.Header.Get("X-Forwarded-Host"); got != "meridian.example.com" {
				t.Errorf("X-Forwarded-Host = %q", got)
			}
			if got := seen.Header.Get("X-Forwarded-Proto"); got != c.want {
				t.Errorf("X-Forwarded-Proto = %q, want %q", got, c.want)
			}
		})
	}
}

func TestProxyStripsTheInternalToken(t *testing.T) {
	target, seen := upstream(t)
	r := httptest.NewRequest("GET", "http://meridian.example.com/", nil)
	r.Header.Set("X-Meridian-Internal", "guessed")
	Proxy(target, ready, false, nil).ServeHTTP(httptest.NewRecorder(), r)

	if v, ok := seen.Header["X-Meridian-Internal"]; ok {
		t.Fatalf("upstream saw X-Meridian-Internal %q", v)
	}
}

func assertStarting(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", w.Code)
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := w.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q", got)
	}
	if got := w.Body.String(); got != "Meridian is starting. Try again in a moment." {
		t.Errorf("body = %q", got)
	}
}

func TestProxyAnswers502WhenNotReady(t *testing.T) {
	target, _ := upstream(t)
	w := httptest.NewRecorder()
	Proxy(target, func() bool { return false }, false, nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	assertStarting(t, w)
}

func TestProxyAnswers502WhenUpstreamRefuses(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := &url.URL{Scheme: "http", Host: l.Addr().String()}
	l.Close()

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	w := httptest.NewRecorder()
	Proxy(closed, ready, false, log).ServeHTTP(w, httptest.NewRequest("GET", "/apps?token=secret", nil))
	assertStarting(t, w)
	line := logs.String()
	for _, want := range []string{"level=WARN", "method=GET", "path=/apps", "connection refused"} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "secret") {
		t.Errorf("log %q carries the query string", line)
	}
}

func TestProxyAnswers504WhenUpstreamIsSilent(t *testing.T) {
	saved := responseHeaderTimeout
	responseHeaderTimeout = 100 * time.Millisecond
	t.Cleanup(func() { responseHeaderTimeout = saved })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(time.Second):
		case <-r.Context().Done():
		}
		io.WriteString(w, "too late")
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	start := time.Now()
	Proxy(target, ready, false, nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if took := time.Since(start); took >= 500*time.Millisecond {
		t.Errorf("answered after %s, want under 500ms", took)
	}
	if w.Code != http.StatusGatewayTimeout {
		t.Errorf("status = %d, want 504", w.Code)
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := w.Body.String(); got != "Meridian's web server took too long to answer. Try again." {
		t.Errorf("body = %q", got)
	}
}

func TestProxyDoesNotLogACanceledRequest(t *testing.T) {
	target, _ := upstream(t)
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	Proxy(target, ready, false, slog.New(slog.NewTextHandler(&logs, nil))).ServeHTTP(httptest.NewRecorder(), r)
	if logs.Len() != 0 {
		t.Errorf("logged a canceled request: %q", logs.String())
	}
}

// TestForwardedAddressReachesTheWebServer runs a browser request through the
// whole HTTP surface: what kamal-proxy put in X-Forwarded-For survives, and
// the connection's own address is added after it.
func TestForwardedAddressReachesTheWebServer(t *testing.T) {
	target, seen := upstream(t)
	env := map[string]string{
		"MERIDIAN_URL":            "http://meridian.example.com",
		"SECRET_KEY_BASE":         "test-secret",
		"MERIDIAN_INTERNAL_TOKEN": "test-token",
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewHandler(api.Deps{
		Config:   cfg,
		Web:      Proxy(target, ready, cfg.HTTPS, nil),
		WebReady: ready,
	}))
	defer srv.Close()

	r, err := http.NewRequest("GET", srv.URL+"/settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Host = "meridian.example.com"
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	got := seen.Header.Get("X-Forwarded-For")
	if !strings.HasPrefix(got, "203.0.113.7, ") || !strings.HasSuffix(got, ", 127.0.0.1") {
		t.Fatalf("X-Forwarded-For = %q, want 203.0.113.7 then the connection's 127.0.0.1", got)
	}
}
