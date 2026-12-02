package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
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

// fakeWriter is a Git host's write side that records the secrets it was sent
// and the workflows it was asked to run.
type fakeWriter struct {
	githost.Writer
	files      map[string]string
	secrets    map[string]string
	dispatches int
}

func (f *fakeWriter) PutSecret(_ context.Context, _ githost.Repo, name, value string) error {
	if f.secrets == nil {
		f.secrets = map[string]string{}
	}
	f.secrets[name] = value
	return nil
}

func (f *fakeWriter) File(_ context.Context, _ githost.Repo, path, _ string) (*githost.Content, error) {
	if c, ok := f.files[path]; ok {
		return &githost.Content{Content: c, SHA: "sha-" + path}, nil
	}
	return nil, githost.ErrNotFound
}

func (f *fakeWriter) WriteFile(context.Context, githost.Repo, string, string, string, string, string) (string, error) {
	return strings.Repeat("b", 40), nil
}

func (f *fakeWriter) DispatchWorkflow(context.Context, githost.Repo, string, map[string]any) error {
	f.dispatches++
	return nil
}

// headReader answers the head of every repository.
type headReader struct{ githost.Host }

func (headReader) HeadSHA(context.Context, githost.Repo) (string, error) {
	return strings.Repeat("a", 40), nil
}

func testVault(t *testing.T) *vault.Vault {
	t.Helper()
	v, err := vault.New(bytes.Repeat([]byte{7}, vault.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// actionsServer is the projects server over the v0.1-synced database, with
// project 1 deployed by nodes, a vault, and a fake Git host's write side.
func actionsServer(t *testing.T, v *vault.Vault) (*projectsServer, *fakeWriter) {
	t.Helper()
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	git := &fakeWriter{files: map[string]string{"deploy/web.production.version": "v42\n"}}
	s.deps.Vault = v
	s.deps.Actions = &actions.Actions{Store: s.deps.Store, Git: git, Reader: headReader{s.deps.Git}, Now: s.deps.Now}
	s.handler = NewHandler(s.deps)
	s.exec(t, `UPDATE projects SET deploy_mode = 'nodes' WHERE id = 1`)
	return s, git
}

func TestPutSecretNodesStoresInVault(t *testing.T) {
	v := testVault(t)
	s, git := actionsServer(t, v)
	w := s.call("PUT", "/api/secrets/4", `{"value":"s3cret-master-key"}`)
	if w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if len(git.secrets) != 0 {
		t.Errorf("GitHub was sent %v, want nothing", git.secrets)
	}
	var nonce, sealed []byte
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT nonce, ciphertext FROM secret_values WHERE project_id = 1 AND name = 'RAILS_MASTER_KEY'`).Scan(&nonce, &sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("s3cret-master-key")) {
		t.Error("the value is stored in the clear")
	}
	if got, err := v.Open(1, "RAILS_MASTER_KEY", nonce, sealed); err != nil || got != "s3cret-master-key" {
		t.Errorf("Open = %q, %v", got, err)
	}
	if n := s.count(t, `SELECT count(*) FROM secret_names WHERE id = 4 AND last_set_at IS NOT NULL`); n != 1 {
		t.Error("the secret is not marked set")
	}
	if e := s.newestEvent(t); e.action != "secret.set" {
		t.Errorf("event: %+v", e)
	}
	if strings.Contains(s.logs.String(), "s3cret-master-key") {
		t.Error("the value was logged")
	}
	if n := s.count(t, `SELECT count(*) FROM events WHERE details LIKE '%s3cret%'`); n != 0 {
		t.Error("the value is in an event")
	}

	// A new name with a first value goes to the vault too.
	if w = s.call("POST", "/api/projects/1/secrets", `{"name":"NEW_ONE","value":"v1"}`); w.Code != 201 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM secret_values WHERE project_id = 1 AND name = 'NEW_ONE'`); n != 1 || len(git.secrets) != 0 {
		t.Errorf("vault rows %d, GitHub %v", n, git.secrets)
	}

	// The two set here are listed as kept in Meridian.
	list := decode[struct {
		Projects []struct {
			Secrets []struct {
				Name     string `json:"name"`
				StoredIn string `json:"stored_in"`
			} `json:"secrets"`
		} `json:"projects"`
	}](t, s.call("GET", "/api/secrets", ""))
	for _, p := range list.Projects {
		for _, sec := range p.Secrets {
			if (sec.Name == "RAILS_MASTER_KEY" || sec.Name == "NEW_ONE") && sec.StoredIn != "meridian" {
				t.Errorf("%s stored_in = %q, want meridian", sec.Name, sec.StoredIn)
			}
		}
	}
}

func TestSecretStoredInComesFromTheData(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	// 1: never set. 2: set in GitHub before the switch. 3 and 4: in Meridian.
	s.exec(t, `UPDATE secret_names SET last_set_at = '2026-12-01 15:00:00' WHERE id IN (2, 4)`)
	s.exec(t, `INSERT INTO secret_values (project_id, name, nonce, ciphertext, created_at, updated_at) VALUES
		(1, 'REGISTRY_PASSWORD', x'00', x'00', '2026-12-01 15:00:00', '2026-12-01 15:00:00'),
		(1, 'RAILS_MASTER_KEY', x'00', x'00', '2026-12-01 15:00:00', '2026-12-01 15:00:00')`)
	storedIn := func() map[string]string {
		list := decode[struct {
			Projects []struct {
				DeployMode string `json:"deploy_mode"`
				Secrets    []struct {
					Name     string `json:"name"`
					StoredIn string `json:"stored_in"`
				} `json:"secrets"`
			} `json:"projects"`
		}](t, s.call("GET", "/api/secrets", ""))
		got := map[string]string{}
		for _, p := range list.Projects {
			got["mode"] = p.DeployMode
			for _, sec := range p.Secrets {
				got[sec.Name] = sec.StoredIn
			}
		}
		return got
	}
	want := map[string]string{
		"mode": "nodes", "API_TOKEN_PRODUCTION": "none", "DATABASE_URL": "github",
		"REGISTRY_PASSWORD": "meridian", "RAILS_MASTER_KEY": "meridian",
	}
	if got := storedIn(); !maps.Equal(got, want) {
		t.Errorf("nodes: %v, want %v", got, want)
	}
	// Back on CI, the data still says where each value is.
	s.exec(t, `UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
	want["mode"] = "ci"
	if got := storedIn(); !maps.Equal(got, want) {
		t.Errorf("ci: %v, want %v", got, want)
	}
}

func TestSetSecretNoticeSaysWhenItApplies(t *testing.T) {
	s, _ := actionsServer(t, testVault(t))
	w := s.call("PUT", "/api/secrets/4", `{"value":"v"}`)
	if want := "RAILS_MASTER_KEY set. The servers restart what reads it within seconds."; !strings.Contains(w.Body.String(), want) {
		t.Errorf("nodes notice: %s", w.Body)
	}
	s.exec(t, `UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
	w = s.call("PUT", "/api/secrets/4", `{"value":"v"}`)
	if want := "RAILS_MASTER_KEY set. Redeploy the apps that use it to pick it up."; !strings.Contains(w.Body.String(), want) {
		t.Errorf("ci notice: %s", w.Body)
	}
}

func TestPutSecretNodesNeedsAKey(t *testing.T) {
	s, git := actionsServer(t, nil)
	w := s.call("PUT", "/api/secrets/4", `{"value":"s3cret"}`)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Set MERIDIAN_SECRETS_KEY before deploying with nodes.") {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if len(git.secrets) != 0 || s.count(t, `SELECT count(*) FROM secret_values`) != 0 {
		t.Errorf("GitHub %v; want nothing sent or stored", git.secrets)
	}
	if w = s.call("POST", "/api/projects/1/secrets", `{"name":"NEW_ONE","value":"v1"}`); w.Code != 422 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if n := s.count(t, `SELECT count(*) FROM secret_names WHERE name = 'NEW_ONE'`); n != 0 {
		t.Errorf("the name was added although its value was refused")
	}
}

func TestPutSecretCIGoesToGitHub(t *testing.T) {
	s, git := actionsServer(t, testVault(t))
	s.exec(t, `UPDATE projects SET deploy_mode = 'ci' WHERE id = 1`)
	if w := s.call("PUT", "/api/secrets/4", `{"value":"s3cret"}`); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if git.secrets["RAILS_MASTER_KEY"] != "s3cret" || s.count(t, `SELECT count(*) FROM secret_values`) != 0 {
		t.Errorf("GitHub %v; want the value there and nothing in Meridian", git.secrets)
	}
	if got := s.call("GET", "/api/secrets", "").Body.String(); !strings.Contains(got, `"stored_in":"github"`) {
		t.Errorf("list: %s", got)
	}
}

func TestRedeployNodesNotice(t *testing.T) {
	s, git := actionsServer(t, nil)
	w := s.call("POST", "/api/apps/3/redeploy", "")
	if w.Code != 201 || !strings.Contains(w.Body.String(), "Asked the servers to deploy v42 again.") {
		t.Fatalf("redeploy: %d %s", w.Code, w.Body)
	}
	if git.dispatches != 0 {
		t.Errorf("%d dispatches, want none", git.dispatches)
	}
}

func TestDeployNoticesFollowTheMode(t *testing.T) {
	for _, tc := range []struct{ mode, deploy, redeploy string }{
		{"nodes", "Committed. The servers will deploy it.", "Asked the servers to deploy v42 again."},
		{"ci", "Committed. CI will deploy it.", "Asked CI to deploy v42 again."},
	} {
		s, _ := actionsServer(t, nil)
		s.exec(t, `UPDATE projects SET deploy_mode = ? WHERE id = 1`, tc.mode)
		w := s.call("POST", "/api/apps/3/deploys", `{"version":"v43"}`)
		if w.Code != 201 || !strings.Contains(w.Body.String(), tc.deploy) {
			t.Errorf("%s deploy: %d %s", tc.mode, w.Code, w.Body)
		}
		w = s.call("POST", "/api/apps/3/redeploy", "")
		if w.Code != 201 || !strings.Contains(w.Body.String(), tc.redeploy) {
			t.Errorf("%s redeploy: %d %s", tc.mode, w.Code, w.Body)
		}
	}
}
