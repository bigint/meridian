package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

const (
	testSecret   = "test-secret-key-base-for-the-api-tests"
	testToken    = "test-internal-token"
	testPassword = "correct horse battery"
	testEmail    = "ada@example.com"
)

type testServer struct {
	deps    Deps
	handler http.Handler
	logs    *bytes.Buffer
	ready   *bool
}

func newServerAt(t *testing.T, meridianURL string) *testServer {
	t.Helper()
	env := map[string]string{
		"MERIDIAN_URL":            meridianURL,
		"SECRET_KEY_BASE":         testSecret,
		"MERIDIAN_INTERNAL_TOKEN": testToken,
		"MERIDIAN_VERSION":        "test-version",
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	st := storetest.NewMigrated(t)
	ready := true
	logs := &bytes.Buffer{}
	d := Deps{
		Config:  cfg,
		Store:   st,
		Auth:    auth.NewService(st, cfg.SecretKeyBase, time.Now),
		Signer:  auth.NewSigner(cfg.SecretKeyBase),
		SignIns: auth.NewLimiter(10, 3*time.Minute, time.Now),
		Web: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "web")
		}),
		WebReady: func() bool { return ready },
		Log:      slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	return &testServer{deps: d, handler: NewHandler(d), logs: logs, ready: &ready}
}

func newServer(t *testing.T) *testServer { return newServerAt(t, "http://meridian.test") }

// do sends a request as a browser on the Meridian host would.
func (s *testServer) do(method, path, body, cookie string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Host = "meridian.test"
	r.Header.Set("Origin", "http://meridian.test")
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: SessionCookie, Value: cookie})
	}
	return s.serve(r)
}

func (s *testServer) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == SessionCookie {
			return c
		}
	}
	t.Fatalf("no %s cookie in %v", SessionCookie, w.Header())
	return nil
}

func firstRunBody() string {
	return `{"setup_code":"` + auth.SetupCode(testSecret) + `","name":"Ada","email_address":"` + testEmail + `","password":"` + testPassword + `"}`
}

func signedUp(t *testing.T) *testServer {
	t.Helper()
	s := newServer(t)
	if w := s.do("POST", "/api/first_run", firstRunBody(), ""); w.Code != 201 {
		t.Fatalf("first run: %d %s", w.Code, w.Body)
	}
	return s
}

// clockedServer is a signed-up server whose clocks, the API's and auth's, a
// test may move. It returns the session cookie's value too.
func clockedServer(t *testing.T) (*testServer, string, *time.Time) {
	t.Helper()
	s := newServer(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s.deps.Now = clock
	s.deps.Auth = auth.NewService(s.deps.Store, s.deps.Config.SecretKeyBase, clock)
	s.handler = NewHandler(s.deps)
	w := s.do("POST", "/api/first_run", firstRunBody(), "")
	if w.Code != 201 {
		t.Fatalf("first run: %d %s", w.Code, w.Body)
	}
	return s, sessionCookie(t, w).Value, &now
}

func credentials(password string) string {
	return `{"email_address":"` + testEmail + `","password":"` + password + `"}`
}

func TestFirstRunCreatesUserAndSignsIn(t *testing.T) {
	s := newServer(t)

	w := s.do("GET", "/api/first_run", "", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"open":true}` {
		t.Fatalf("first_run before: %d %s", w.Code, w.Body)
	}

	w = s.do("POST", "/api/first_run", firstRunBody(), "")
	if w.Code != 201 {
		t.Fatalf("POST first_run: %d %s", w.Code, w.Body)
	}
	c := sessionCookie(t, w)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure {
		t.Errorf("cookie attributes: %+v", c)
	}
	if !c.Expires.After(time.Now().Add(auth.MaxAge - time.Hour)) {
		t.Errorf("cookie expires %v, want about now + MaxAge", c.Expires)
	}

	w = s.do("GET", "/api/session", "", c.Value)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"display_name":"Ada"`) || !strings.Contains(w.Body.String(), `"version":"test-version"`) {
		t.Fatalf("GET session: %d %s", w.Code, w.Body)
	}

	w = s.do("GET", "/api/first_run", "", "")
	if strings.TrimSpace(w.Body.String()) != `{"open":false}` {
		t.Errorf("first_run after: %s", w.Body)
	}
	if w = s.do("POST", "/api/first_run", firstRunBody(), ""); w.Code != 409 {
		t.Errorf("second POST first_run: %d, want 409", w.Code)
	}
}

func TestSessionCookieIsSecureOverHTTPS(t *testing.T) {
	s := newServerAt(t, "https://meridian.test")
	r := httptest.NewRequest("POST", "/api/first_run", strings.NewReader(firstRunBody()))
	r.Host = "meridian.test"
	r.Header.Set("Origin", "https://meridian.test")
	r.Header.Set("X-Forwarded-Proto", "https")
	w := s.serve(r)
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if c := sessionCookie(t, w); !c.Secure {
		t.Error("cookie is not Secure")
	}
}

func TestFirstRunWrongCode(t *testing.T) {
	s := newServer(t)
	body := `{"setup_code":"wrong","name":"Ada","email_address":"` + testEmail + `","password":"` + testPassword + `"}`
	w := s.do("POST", "/api/first_run", body, "")
	want := `{"errors":{"setup_code":["doesn't match the one in Meridian's log"]}}`
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

func TestSignInAndOut(t *testing.T) {
	s := signedUp(t)
	w := s.do("POST", "/api/session", credentials(testPassword), "")
	if w.Code != 204 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	c := sessionCookie(t, w)
	if s.do("GET", "/api/session", "", c.Value).Code != 200 {
		t.Fatal("new cookie is not signed in")
	}

	w = s.do("DELETE", "/api/session", "", c.Value)
	if w.Code != 204 {
		t.Fatalf("sign out: %d", w.Code)
	}
	cleared := sessionCookie(t, w)
	if cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.HttpOnly || cleared.Path != "/" {
		t.Errorf("cleared cookie: %+v (header %q)", cleared, w.Header().Get("Set-Cookie"))
	}
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("Set-Cookie %q lacks Max-Age=0", w.Header().Get("Set-Cookie"))
	}
	if s.do("GET", "/api/session", "", c.Value).Code != 401 {
		t.Error("old cookie still signed in")
	}
	if w = s.do("DELETE", "/api/session", "", ""); w.Code != 204 {
		t.Errorf("sign out without cookie: %d, want 204", w.Code)
	}
}

func TestSignInWrongPassword(t *testing.T) {
	s := signedUp(t)
	w := s.do("POST", "/api/session", credentials("not the password"), "")
	if w.Code != 401 || strings.TrimSpace(w.Body.String()) != `{"error":"Try another email address or password."}` {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Errorf("unexpected Set-Cookie %q", w.Header().Get("Set-Cookie"))
	}
}

func TestSignInMalformedBody(t *testing.T) {
	s := signedUp(t)
	for body, want := range map[string]int{
		`{}`:                                    401,
		`{"email_address": "", "password": ""}`: 401,
		`{"email_address": 5}`:                  400,
		`not json`:                              400,
	} {
		if w := s.do("POST", "/api/session", body, ""); w.Code != want {
			t.Errorf("body %q: %d %s, want %d", body, w.Code, w.Body, want)
		}
	}
}

func TestSignInRateLimit(t *testing.T) {
	s := newServer(t)
	// An empty body fails fast, without a bcrypt comparison.
	for i := 1; i <= 10; i++ {
		if w := s.do("POST", "/api/session", `{}`, ""); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	w := s.do("POST", "/api/session", `{}`, "")
	if w.Code != 429 || w.Header().Get("Retry-After") != "180" || strings.TrimSpace(w.Body.String()) != `{"error":"Try again later."}` {
		t.Errorf("11th attempt: %d %s Retry-After=%q", w.Code, w.Body, w.Header().Get("Retry-After"))
	}
}

func TestBadCookiesAreSignedOut(t *testing.T) {
	s := signedUp(t)
	deleted := s.deps.Signer.Sign(9999)
	for _, v := range []string{"garbage", "abc--def", deleted} {
		if w := s.do("GET", "/api/session", "", v); w.Code != 401 {
			t.Errorf("cookie %q: %d, want 401", v, w.Code)
		}
	}
	if w := s.do("GET", "/api/session", "", ""); w.Code != 401 {
		t.Errorf("no cookie: %d, want 401", w.Code)
	}
}

func TestPasswordNeverLogged(t *testing.T) {
	s := signedUp(t)
	const password = "sup3r-s3cret-passw0rd"
	s.do("POST", "/api/session", credentials(password), "")
	s.do("POST", "/api/first_run", `{"setup_code":"x","password":"`+password+`"}`, "")
	if s.logs.Len() == 0 {
		t.Fatal("nothing was logged")
	}
	if strings.Contains(s.logs.String(), password) {
		t.Errorf("log contains the password:\n%s", s.logs)
	}
}

func TestRequestLogLine(t *testing.T) {
	s := newServer(t)
	s.do("GET", "/api/first_run?secret=1", "", "")
	line := s.logs.String()
	for _, want := range []string{"method=GET", "path=/api/first_run", "status=200", "duration=", "request_id="} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "secret") {
		t.Errorf("log %q contains the query string", line)
	}
}

func TestUp(t *testing.T) {
	s := newServer(t)
	if w := s.do("GET", "/up", "", ""); w.Code != 200 || w.Body.String() != "ok" {
		t.Errorf("up: %d %q", w.Code, w.Body)
	}
	*s.ready = false
	if w := s.do("GET", "/up", "", ""); w.Code != 503 || w.Body.String() != "starting" {
		t.Errorf("up while starting: %d %q", w.Code, w.Body)
	}
}

func TestOtherPathsGoToWeb(t *testing.T) {
	s := newServer(t)
	if w := s.do("GET", "/anything", "", ""); w.Body.String() != "web" {
		t.Errorf("got %q", w.Body)
	}
	if w := s.do("GET", "/api/nope", "", ""); w.Code != 401 || w.Body.String() == "web" {
		t.Errorf("unknown API path: %d %q", w.Code, w.Body)
	}
}
