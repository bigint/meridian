package githost

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost/githubtest"
)

// clock is a time the test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// env is a GitHub client pointed at a fake GitHub, sharing the fake's clock.
type env struct {
	gh    *GitHub
	fake  *githubtest.Server
	clock *clock
	api   string // the fake's address, no trailing slash

	mu       sync.Mutex
	statuses []int // the status of every answer, oldest first
}

func (e *env) lastStatus() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.statuses[len(e.statuses)-1]
}

type statusRecorder struct {
	http.ResponseWriter
	e *env
}

func (r *statusRecorder) WriteHeader(status int) {
	r.e.mu.Lock()
	r.e.statuses = append(r.e.statuses, status)
	r.e.mu.Unlock()
	r.ResponseWriter.WriteHeader(status)
}

// newGitHub points cfg's APIURL at a fake GitHub served by httptest and
// returns the client, the fake and the clock both read. The clock starts at
// the wall clock's second, since installation tokens expire by the wall clock.
func newGitHub(t *testing.T, cfg Config) *env {
	t.Helper()
	e := &env{fake: githubtest.New(), clock: &clock{now: time.Now().UTC().Truncate(time.Second)}}
	e.fake.Now = e.clock.Now
	e.fake.PersonalToken = cfg.Token
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.fake.ServeHTTP(&statusRecorder{ResponseWriter: w, e: e}, r)
	}))
	t.Cleanup(srv.Close)
	e.api = srv.URL
	cfg.APIURL = srv.URL + "/"
	e.gh = NewGitHub(cfg, e.clock.Now)
	return e
}

var infra = Repo{FullName: "example/infra", Branch: "main", InstallationID: 1}

const branchPath = "/repos/example/infra/branches/main"

func tokenEnv(t *testing.T) *env {
	t.Helper()
	e := newGitHub(t, Config{Token: "ghp_test"})
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: map[string]string{"deploy/web.yml": "service: web\n"}})
	return e
}

var (
	appKeyOnce sync.Once
	appKey     *rsa.PrivateKey
	appKeyPEM  string
)

// testAppKey is a 2048-bit RSA key, as GitHub gives an App, in PKCS#1 PEM.
func testAppKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	appKeyOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		appKey = key
		appKeyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	})
	return appKey, appKeyPEM
}

func appEnv(t *testing.T) *env {
	t.Helper()
	_, keyPEM := testAppKey(t)
	e := newGitHub(t, Config{AppID: "12345", PrivateKey: keyPEM})
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: map[string]string{"deploy/web.yml": "service: web\n"}})
	return e
}

// asError is err as an *Error, failing the test when it is not one.
func asError(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("got %T %v, want an *Error", err, err)
	}
	return e
}

func TestTokenMode(t *testing.T) {
	e := tokenEnv(t)
	sha, err := e.gh.HeadSHA(context.Background(), Repo{FullName: "example/infra", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if sha != strings.Repeat("a", 40) {
		t.Fatalf("HeadSHA = %q", sha)
	}
	requests := e.fake.Requests()
	if len(requests) != 1 || requests[0].Header.Get("Authorization") != "Bearer ghp_test" {
		t.Fatalf("requests: %+v", requests)
	}
	if n := e.fake.Count("", "/app/installations"); n != 0 {
		t.Fatalf("%d requests for an installation token", n)
	}
}

func TestAppModeMintsOneInstallationToken(t *testing.T) {
	key, keyPEM := testAppKey(t)
	e := newGitHub(t, Config{AppID: "12345", PrivateKey: keyPEM})
	e.fake.SetRepo("example/infra", githubtest.Repo{})
	repo := Repo{FullName: "example/infra", Branch: "main", InstallationID: 7}
	for range 2 {
		if sha, err := e.gh.HeadSHA(context.Background(), repo); err != nil || sha != strings.Repeat("a", 40) {
			t.Fatalf("HeadSHA = %q, %v", sha, err)
		}
	}
	if n := e.fake.Count("POST", "/app/installations/7/access_tokens"); n != 1 {
		t.Fatalf("%d access token requests, want 1", n)
	}
	var jwt string
	for _, r := range e.fake.Requests() {
		switch r.Path {
		case "/app/installations/7/access_tokens":
			jwt = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		case branchPath:
			if got := r.Header.Get("Authorization"); !strings.HasSuffix(got, " "+githubtest.IssuedToken) {
				t.Fatalf("branch read with %q, want the installation token", got)
			}
		}
	}
	claims := verifyJWT(t, jwt, &key.PublicKey)
	if claims["iss"] != "12345" {
		t.Fatalf("iss = %v", claims["iss"])
	}
}

// verifyJWT checks an RS256 JWT's signature with key and returns its claims.
func verifyJWT(t *testing.T, token string, key *rsa.PublicKey) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %d parts", len(parts))
	}
	var header struct{ Alg string }
	decodeSegment(t, parts[0], &header)
	if header.Alg != "RS256" {
		t.Fatalf("alg %q", header.Alg)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatalf("JWT signature: %v", err)
	}
	claims := map[string]any{}
	decodeSegment(t, parts[1], &claims)
	return claims
}

func decodeSegment(t *testing.T, segment string, v any) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

func TestAppKeyWithLiteralNewlines(t *testing.T) {
	_, keyPEM := testAppKey(t)
	c, err := config.Load(func(k string) string {
		return map[string]string{
			"MERIDIAN_URL":           "http://localhost:3000",
			"SECRET_KEY_BASE":        "s",
			"GITHUB_APP_ID":          "12345",
			"GITHUB_APP_PRIVATE_KEY": strings.ReplaceAll(keyPEM, "\n", `\n`),
		}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	e := newGitHub(t, Config{AppID: c.GitHubAppID, PrivateKey: c.GitHubAppPrivateKey, Token: c.GitHubToken})
	e.fake.SetRepo("example/infra", githubtest.Repo{})
	if sha, err := e.gh.HeadSHA(context.Background(), infra); err != nil || sha != strings.Repeat("a", 40) {
		t.Fatalf("HeadSHA = %q, %v", sha, err)
	}
	if n := e.fake.Count("POST", "/app/installations/1/access_tokens"); n != 1 {
		t.Fatalf("%d access token requests, want 1", n)
	}
}

func TestBadAppKey(t *testing.T) {
	e := newGitHub(t, Config{AppID: "12345", PrivateKey: "not a key"})
	_, err := e.gh.HeadSHA(context.Background(), infra)
	got := asError(t, err).Message
	if got != "GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App" {
		t.Fatalf("message %q", got)
	}
	if strings.Contains(err.Error(), "not a key") {
		t.Fatalf("the key is in the message: %q", err.Error())
	}
}

func TestCheckApp(t *testing.T) {
	_, keyPEM := testAppKey(t)
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{}, ""},
		{Config{Token: "ghp_test"}, ""},
		{Config{AppID: "12345", PrivateKey: keyPEM}, ""},
		{Config{AppID: "12345"}, "The GitHub App needs both GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY: only one is set"},
		{Config{PrivateKey: "not a key", Token: "ghp_test"}, "The GitHub App needs both GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY: only one is set"},
		{Config{AppID: "app-12345", PrivateKey: keyPEM}, "GITHUB_APP_ID isn't a number: use the App ID from the App's settings page"},
		{Config{AppID: "12345", PrivateKey: "not a key"}, "GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App"},
	} {
		err := c.cfg.CheckApp()
		got := ""
		if err != nil {
			got = asError(t, err).Message
		}
		if got != c.want {
			t.Errorf("AppID %q: CheckApp() = %q, want %q", c.cfg.AppID, got, c.want)
		}
	}
}

// The installation token goes with every request the client sends: a
// redirect to another host must not take it there.
func TestAppModeRefusesARedirectToAnotherHost(t *testing.T) {
	var elsewhere []string
	var mu sync.Mutex
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer other.Close()

	e := appEnv(t)
	e.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusFound, Header: map[string]string{"Location": other.URL + branchPath}})
	_, err := e.gh.HeadSHA(context.Background(), infra)
	if got := asError(t, err).Message; !strings.Contains(got, "refused a redirect to another host") {
		t.Fatalf("message %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(elsewhere) != 0 {
		t.Fatalf("the redirect was followed, with %q", elsewhere)
	}
}

// Another installation may not be allowed to read a blob one read.
func TestBlobCacheIsPerInstallation(t *testing.T) {
	e := appEnv(t)
	content := "service: web\n"
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: map[string]string{"deploy/web.yml": content}})
	for _, id := range []int64{1, 2, 1, 2} {
		repo := Repo{FullName: "example/infra", Branch: "main", InstallationID: id}
		if got, err := e.gh.Blob(context.Background(), repo, githubtest.BlobSHA(content)); err != nil || got != content {
			t.Fatalf("installation %d: Blob = %q, %v", id, got, err)
		}
	}
	if n := e.fake.Count("GET", "/repos/example/infra/git/blobs/"); n != 2 {
		t.Fatalf("%d blob requests, want 2: one per installation", n)
	}
}

func TestNotConnected(t *testing.T) {
	e := newGitHub(t, Config{})
	_, err := e.gh.HeadSHA(context.Background(), infra)
	if got := asError(t, err).Message; got != "GitHub isn't connected: set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, or GITHUB_TOKEN" {
		t.Fatalf("message %q", got)
	}
	if len(e.fake.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestAppModeNeedsAnInstallation(t *testing.T) {
	e := appEnv(t)
	_, err := e.gh.HeadSHA(context.Background(), Repo{FullName: "example/infra", Branch: "main"})
	if got := asError(t, err).Message; got != "This project has no GitHub App installation ID: edit the project and add it" {
		t.Fatalf("message %q", got)
	}
	if len(e.fake.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestReadsCarryETags(t *testing.T) {
	e := tokenEnv(t)
	started := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	e.fake.SetRepo("example/infra", githubtest.Repo{Runs: []githubtest.Run{{
		ID: 42, Path: ".github/workflows/meridian-deploy.yml", HeadSHA: strings.Repeat("a", 40), HeadBranch: "main",
		Event: "push", Status: "in_progress", DisplayTitle: "Deploy web", HTMLURL: "https://github.example.com/example/infra/actions/runs/42",
		RunStartedAt: &started, UpdatedAt: started.Add(time.Minute),
	}}})
	ctx := context.Background()

	first, err := e.gh.HeadSHA(ctx, infra)
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.gh.HeadSHA(ctx, infra)
	if err != nil || second != first {
		t.Fatalf("second HeadSHA = %q, %v; want %q", second, err, first)
	}
	if status := e.lastStatus(); status != http.StatusNotModified {
		t.Fatalf("second branch read answered %d", status)
	}

	runs, err := e.gh.WorkflowRuns(ctx, infra)
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.gh.WorkflowRuns(ctx, infra)
	if err != nil || fmt.Sprint(again) != fmt.Sprint(runs) {
		t.Fatalf("second WorkflowRuns = %+v, %v; want %+v", again, err, runs)
	}
	if status := e.lastStatus(); status != http.StatusNotModified {
		t.Fatalf("second runs read answered %d", status)
	}
	want := WorkflowRun{
		ID: 42, Path: ".github/workflows/meridian-deploy.yml", HeadSHA: strings.Repeat("a", 40), HeadBranch: "main",
		Event: "push", Status: "in_progress", DisplayTitle: "Deploy web", HTMLURL: "https://github.example.com/example/infra/actions/runs/42",
		RunStartedAt: started, UpdatedAt: started.Add(time.Minute),
	}
	if len(runs) != 1 || !runs[0].RunStartedAt.Equal(want.RunStartedAt) || !runs[0].UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("runs %+v", runs)
	}
	runs[0].RunStartedAt, runs[0].UpdatedAt = want.RunStartedAt, want.UpdatedAt
	if runs[0] != want {
		t.Fatalf("run %+v, want %+v", runs[0], want)
	}

	var conditional int
	for _, r := range e.fake.Requests() {
		if r.Header.Get("If-None-Match") != "" {
			conditional++
		}
	}
	if conditional != 2 {
		t.Fatalf("%d requests sent If-None-Match, want 2", conditional)
	}
	if n := e.fake.Count("GET", "/repos/example/infra/actions/runs"); n != 2 {
		t.Fatalf("%d runs requests", n)
	}
	q := e.fake.Requests()[len(e.fake.Requests())-1].Query
	if !strings.Contains(q, "branch=main") || !strings.Contains(q, "per_page=20") {
		t.Fatalf("runs query %q", q)
	}
}

func TestTreeListsBlobsOnly(t *testing.T) {
	e := tokenEnv(t)
	files := map[string]string{"deploy/web.yml": "service: web\n", "config/deploy.yml": "service: api\n", "README.md": "# Infra\n"}
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: files})
	entries, err := e.gh.Tree(context.Background(), infra, strings.Repeat("a", 40))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(files) {
		t.Fatalf("entries %+v", entries)
	}
	for _, entry := range entries {
		content, ok := files[entry.Path]
		if !ok || entry.SHA != githubtest.BlobSHA(content) {
			t.Fatalf("entry %+v", entry)
		}
	}
}

func TestTreeRefusesTruncated(t *testing.T) {
	e := tokenEnv(t)
	head := strings.Repeat("7", 40)
	e.fake.SetRepo("example/infra", githubtest.Repo{Head: head, Truncated: true, Files: map[string]string{"deploy/web.yml": "service: web\n"}})
	_, err := e.gh.Tree(context.Background(), infra, head)
	if got := asError(t, err).Message; got != "GitHub truncated the tree of 7777777: the repository has too many files to read" {
		t.Fatalf("message %q", got)
	}
}

func TestBlobIsCachedBySHA(t *testing.T) {
	e := tokenEnv(t)
	content := strings.Repeat("service: web\n", 10)
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: map[string]string{"deploy/web.yml": content}})
	for range 2 {
		got, err := e.gh.Blob(context.Background(), infra, githubtest.BlobSHA(content))
		if err != nil || got != content {
			t.Fatalf("Blob = %q, %v", got, err)
		}
	}
	if n := e.fake.Count("GET", "/repos/example/infra/git/blobs/"); n != 1 {
		t.Fatalf("%d blob requests, want 1", n)
	}
}

func TestCachesStayWithinTheirLimits(t *testing.T) {
	defer func(blobs, etags int) { blobCacheLimit, etagEntryLimit = blobs, etags }(blobCacheLimit, etagEntryLimit)
	blobCacheLimit = 1 << 10
	etagEntryLimit = 16
	e := tokenEnv(t)

	files := map[string]string{}
	var shas []string
	for _, c := range "abc" {
		content := strings.Repeat(string(c), 600)
		files["deploy/"+string(c)+".yml"] = content
		shas = append(shas, githubtest.BlobSHA(content))
	}
	e.fake.SetRepo("example/infra", githubtest.Repo{Files: files})
	for _, sha := range append(shas, shas[0]) {
		if _, err := e.gh.Blob(context.Background(), infra, sha); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.fake.Count("GET", "/repos/example/infra/git/blobs/"); n != 4 {
		t.Fatalf("%d blob requests, want 4", n)
	}

	// No answer is over 16 bytes, so none is remembered for its ETag.
	for range 2 {
		if _, err := e.gh.HeadSHA(context.Background(), infra); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range e.fake.Requests() {
		if r.Header.Get("If-None-Match") != "" {
			t.Fatalf("%s sent If-None-Match", r.Path)
		}
	}
}

func TestCommitsUseTheCommitterDate(t *testing.T) {
	e := tokenEnv(t)
	now := e.clock.Now()
	sha := strings.Repeat("c", 40)
	e.fake.SetRepo("example/infra", githubtest.Repo{History: map[string][]githubtest.Commit{"deploy/web.version": {{
		SHA: sha, Content: "v2\n", Author: "Grace Example", Message: "Release web v2\n\nWith the new checkout.",
		AuthoredAt: now.Add(-24 * time.Hour), CommittedAt: now.Add(-time.Minute),
	}}}})
	commits, err := e.gh.Commits(context.Background(), infra, "deploy/web.version", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("commits %+v", commits)
	}
	c := commits[0]
	if c.SHA != sha || c.Author != "Grace Example" || c.Message != "Release web v2\n\nWith the new checkout." || !c.CommittedAt.Equal(now.Add(-time.Minute)) {
		t.Fatalf("commit %+v", c)
	}
	q := e.fake.Requests()[0].Query
	if !strings.Contains(q, "sha=main") || !strings.Contains(q, "path=deploy%2Fweb.version") || !strings.Contains(q, "per_page=20") {
		t.Fatalf("commits query %q", q)
	}
}

func TestFilesAtBatchesByHundred(t *testing.T) {
	e := tokenEnv(t)
	there, gone := strings.Repeat("c", 40), strings.Repeat("d", 40)
	e.fake.SetRepo("example/infra", githubtest.Repo{
		Files: map[string]string{"deploy/web.version": "v3\n"},
		History: map[string][]githubtest.Commit{"deploy/web.version": {
			{SHA: there, Content: "v1\n"},
			{SHA: gone, Missing: true},
		}},
	})
	refs := []FileRef{{SHA: there, Path: "deploy/web.version"}, {SHA: gone, Path: "deploy/web.version"}}
	for i := range 99 {
		refs = append(refs, FileRef{SHA: fmt.Sprintf("%040x", i), Path: "deploy/web.version"})
	}
	refs = append(refs, FileRef{SHA: there, Path: "deploy/web.version"})

	texts, err := e.gh.FilesAt(context.Background(), infra, refs)
	if err != nil {
		t.Fatal(err)
	}
	if n := e.fake.Count("POST", "/graphql"); n != 2 {
		t.Fatalf("%d GraphQL requests, want 2", n)
	}
	if len(texts) != 101 {
		t.Fatalf("%d texts, want 101", len(texts))
	}
	if text := texts[refs[0]]; text == nil || *text != "v1\n" {
		t.Fatalf("text at %s: %v", there, text)
	}
	if text, ok := texts[refs[1]]; !ok || text != nil {
		t.Fatalf("text at %s: %v, %v; want nil", gone, text, ok)
	}
	if text := texts[refs[2]]; text == nil || *text != "v3\n" {
		t.Fatalf("text at %s: %v", refs[2].SHA, text)
	}

	none, err := e.gh.FilesAt(context.Background(), infra, nil)
	if err != nil || len(none) != 0 {
		t.Fatalf("no refs: %v, %v", none, err)
	}
	if n := e.fake.Count("POST", "/graphql"); n != 2 {
		t.Fatalf("no refs made a request")
	}
}

func TestGraphQLErrors(t *testing.T) {
	e := tokenEnv(t)
	e.fake.Fail("POST", "/graphql", githubtest.Response{Status: http.StatusOK, Body: `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`})
	_, err := e.gh.FilesAt(context.Background(), infra, []FileRef{{SHA: strings.Repeat("a", 40), Path: "deploy/web.version"}})
	if got := asError(t, err).Message; got != "Resource not accessible by integration" {
		t.Fatalf("message %q", got)
	}

	e.fake.Clear()
	e.fake.Fail("POST", "/graphql", githubtest.Response{Status: http.StatusOK, Body: `{"data":{"repository":null}}`})
	_, err = e.gh.FilesAt(context.Background(), infra, []FileRef{{SHA: strings.Repeat("a", 40), Path: "deploy/web.version"}})
	if got := asError(t, err).Message; got != "GitHub's GraphQL API answered without the repository" {
		t.Fatalf("message %q", got)
	}
}

func TestNotFound(t *testing.T) {
	e := tokenEnv(t)
	_, err := e.gh.HeadSHA(context.Background(), Repo{FullName: "example/missing", Branch: "main"})
	ge := asError(t, err)
	if !errors.Is(err, ErrNotFound) || !strings.Contains(ge.Message, "404") {
		t.Fatalf("error %q, kind %v", ge.Message, ge.Kind)
	}
	want := "GET " + e.api + "/repos/example/missing/branches/main: 404 - Not Found"
	if ge.Message != want {
		t.Fatalf("message %q, want %q", ge.Message, want)
	}
}

func TestServerErrorIsAnError(t *testing.T) {
	e := tokenEnv(t)
	e.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusBadGateway})
	_, err := e.gh.HeadSHA(context.Background(), infra)
	ge := asError(t, err)
	if ge.Kind != nil || ge.Message != "GET "+e.api+branchPath+": 502" {
		t.Fatalf("error %q, kind %v", ge.Message, ge.Kind)
	}
}

func TestARequestGitHubNeverAnswersGivesUp(t *testing.T) {
	defer func(d time.Duration) { requestTimeout = d }(requestTimeout)
	requestTimeout = 200 * time.Millisecond
	e := tokenEnv(t)
	e.fake.OnRequest = func(githubtest.Request) { time.Sleep(time.Second) }

	start := time.Now()
	_, err := e.gh.HeadSHA(context.Background(), infra)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("gave up after %v", elapsed)
	}
	if got := asError(t, err).Message; !strings.HasPrefix(got, "GET "+e.api+branchPath+": ") {
		t.Fatalf("message %q", got)
	}
}

func TestCallerContextEndingIsReturnedAsItIs(t *testing.T) {
	e := tokenEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.gh.HeadSHA(ctx, infra); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestErrorsNeverCarryCredentials(t *testing.T) {
	const token = "ghp_s3cr3t_t0ken"
	e := newGitHub(t, Config{Token: token})
	e.fake.SetRepo("example/infra", githubtest.Repo{})
	e.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusInternalServerError, Body: `{"message":"Server Error"}`})
	_, err := e.gh.HeadSHA(context.Background(), infra)
	if asError(t, err); strings.Contains(err.Error(), token) {
		t.Fatalf("the token is in %q", err.Error())
	}

	_, keyPEM := testAppKey(t)
	e = newGitHub(t, Config{AppID: "12345", PrivateKey: keyPEM})
	e.fake.SetRepo("example/infra", githubtest.Repo{})
	e.fake.Fail("POST", "/app/installations/", githubtest.Response{Status: http.StatusInternalServerError, Body: `{"message":"Server Error"}`})
	_, err = e.gh.HeadSHA(context.Background(), infra)
	message := asError(t, err).Message
	if !strings.Contains(message, "500") {
		t.Fatalf("message %q", message)
	}
	jwt := strings.TrimPrefix(e.fake.Requests()[0].Header.Get("Authorization"), "Bearer ")
	if jwt == "" || strings.Contains(message, jwt) {
		t.Fatalf("the JWT is in %q", message)
	}
	for _, line := range strings.Split(keyPEM, "\n") {
		if line != "" && strings.Contains(message, line) {
			t.Fatalf("a line of the key is in %q", message)
		}
	}
}

// untar reads a gzip tar into path to content, failing the test on bad input.
func untar(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = string(body)
	}
}

func TestTarballFollowsRedirect(t *testing.T) {
	e := appEnv(t)
	head := strings.Repeat("b", 40)
	e.fake.SetRepo("example/infra", githubtest.Repo{Head: head, Files: map[string]string{"Dockerfile": "FROM scratch\n", "src/main.go": "package main\n"}})
	repo := Repo{FullName: "example/infra", Branch: "main", InstallationID: 7}

	body, err := e.gh.Tarball(context.Background(), repo, head)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	files := untar(t, body)
	want := map[string]string{
		"example-infra-bbbbbbb/Dockerfile":  "FROM scratch\n",
		"example-infra-bbbbbbb/src/main.go": "package main\n",
	}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	for name, content := range want {
		if files[name] != content {
			t.Fatalf("%s = %q, want %q", name, files[name], content)
		}
	}

	// The API call carries the installation's credentials; the download is
	// pre-signed and carries none.
	var api, download int
	for _, r := range e.fake.Requests() {
		switch {
		case strings.HasPrefix(r.Path, "/repos/example/infra/tarball/"):
			api++
			if got := r.Header.Get("Authorization"); !strings.HasSuffix(got, " "+githubtest.IssuedToken) {
				t.Fatalf("tarball API call sent %q", got)
			}
		case strings.HasPrefix(r.Path, "/_codeload/"):
			download++
			if got := r.Header.Get("Authorization"); got != "" {
				t.Fatalf("download sent credentials %q", got)
			}
		}
	}
	if api != 1 || download != 1 {
		t.Fatalf("api %d, download %d", api, download)
	}
}

func TestTarballNotFound(t *testing.T) {
	e := appEnv(t)
	repo := Repo{FullName: "example/infra", Branch: "main", InstallationID: 7}
	if _, err := e.gh.Tarball(context.Background(), repo, strings.Repeat("c", 40)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown commit: %v", err)
	}
	if _, err := e.gh.Tarball(context.Background(), Repo{FullName: "example/gone", InstallationID: 7}, "abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
	e.fake.Fail("GET", "/repos/example/infra/tarball/", githubtest.Response{Status: 403, Body: `{"message":"Resource not accessible by integration"}`})
	if _, err := e.gh.Tarball(context.Background(), repo, strings.Repeat("a", 40)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("403: %v", err)
	}
}

func TestDefaultBranch(t *testing.T) {
	e := appEnv(t)
	e.fake.SetRepo("example/infra", githubtest.Repo{Branch: "trunk"})
	repo := Repo{FullName: "example/infra", InstallationID: 7}
	got, err := e.gh.DefaultBranch(context.Background(), repo)
	if err != nil || got != "trunk" {
		t.Fatalf("DefaultBranch = %q, %v", got, err)
	}
	if _, err := e.gh.DefaultBranch(context.Background(), Repo{FullName: "example/gone", InstallationID: 7}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
	e.fake.Fail("GET", "/repos/example/infra", githubtest.Response{Status: 403, Body: `{"message":"Resource not accessible by integration"}`})
	if _, err := e.gh.DefaultBranch(context.Background(), repo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("403: %v", err)
	}
}

func TestTarballDownloadErrorsHideTheSignedURL(t *testing.T) {
	e := appEnv(t)
	repo := Repo{FullName: "example/infra", Branch: "main", InstallationID: 7}
	sha := strings.Repeat("a", 40)
	redirect := func(location string) {
		e.fake.Clear()
		e.fake.Fail("GET", "/repos/example/infra/tarball/", githubtest.Response{Status: 302, Header: map[string]string{"Location": location}})
	}

	// A status error: the fake has no such codeload path.
	redirect(e.api + "/_codeload/nope?token=SECRET")
	_, err := e.gh.Tarball(context.Background(), repo, sha)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("status error: %v", err)
	}

	// A transport error: nothing listens there.
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()
	redirect(addr + "/x?token=SECRET")
	_, err = e.gh.Tarball(context.Background(), repo, sha)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("transport error: %v", err)
	}
}

func TestTarballDownloadThatNeverAnswersIsCutOff(t *testing.T) {
	old := downloadHeaderTimeout
	downloadHeaderTimeout = 100 * time.Millisecond
	t.Cleanup(func() { downloadHeaderTimeout = old })
	release := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	t.Cleanup(func() { close(release); silent.Close() })

	e := appEnv(t)
	e.fake.Fail("GET", "/repos/example/infra/tarball/", githubtest.Response{Status: 302, Header: map[string]string{"Location": silent.URL + "/x?token=SECRET"}})
	_, err := e.gh.Tarball(context.Background(), Repo{FullName: "example/infra", Branch: "main", InstallationID: 7}, strings.Repeat("a", 40))
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err = %v", err)
	}
}

func TestBranchCommits(t *testing.T) {
	e := appEnv(t)
	code, version := strings.Repeat("c", 40), strings.Repeat("d", 40)
	e.fake.SetRepo("example/app", githubtest.Repo{Branch: "trunk", History: map[string][]githubtest.Commit{"": {
		{SHA: version, Message: "deploy(web): ccccccc\n\n[skip ci]"},
		{SHA: code, Message: "Add the checkout"},
	}}})
	repo := Repo{FullName: "example/app", Branch: "trunk", InstallationID: 7}
	got, err := e.gh.BranchCommits(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].SHA != version || got[0].Message != "deploy(web): ccccccc\n\n[skip ci]" ||
		got[1].SHA != code || got[1].Message != "Add the checkout" {
		t.Fatalf("BranchCommits = %+v", got)
	}
	var q string
	for _, r := range e.fake.Requests() {
		if strings.HasSuffix(r.Path, "/commits") {
			q = r.Query
		}
	}
	if !strings.Contains(q, "sha=trunk") || !strings.Contains(q, "per_page=20") || strings.Contains(q, "path=") {
		t.Fatalf("commits query %q", q)
	}

	if _, err := e.gh.BranchCommits(context.Background(), Repo{FullName: "example/gone", Branch: "main", InstallationID: 7}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
	e.fake.Fail("GET", "/repos/example/app/commits", githubtest.Response{Status: 403, Body: `{"message":"Resource not accessible by integration"}`})
	if _, err := e.gh.BranchCommits(context.Background(), repo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("403: %v", err)
	}
	e.fake.Clear()
	e.fake.Fail("GET", "/repos/example/app/commits", githubtest.Response{Status: 500, Body: `{"message":"boom"}`})
	if _, err := e.gh.BranchCommits(context.Background(), repo); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("500: %v, want an error that is not ErrNotFound", err)
	}
}
