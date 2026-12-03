package githubtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var epoch = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// files are what example/infra holds.
var files = map[string]string{"Dockerfile": "FROM scratch\n", "src/main.go": "package main\n"}

// fixture is a fake holding example/infra, with the clock stopped, and a
// server in front of it.
func fixture(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	s := New()
	s.Now = func() time.Time { return epoch }
	s.SetRepo("example/infra", Repo{Files: files})
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, ts
}

type answer struct {
	Status int
	Header http.Header
	Body   []byte
}

func do(t *testing.T, ts *httptest.Server, method, path, body string, header map[string]string) answer {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer ghs_test")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answer{res.StatusCode, res.Header, b}
}

func get(t *testing.T, ts *httptest.Server, path string) answer {
	t.Helper()
	return do(t, ts, http.MethodGet, path, "", nil)
}

func decode(t *testing.T, a answer, into any) {
	t.Helper()
	if err := json.Unmarshal(a.Body, into); err != nil {
		t.Fatalf("decoding %q: %v", a.Body, err)
	}
}

func TestBranch(t *testing.T) {
	_, ts := fixture(t)
	a := get(t, ts, "/repos/example/infra/branches/main")
	var branch struct {
		Name   string
		Commit struct{ SHA string }
	}
	decode(t, a, &branch)
	if a.Status != 200 || branch.Name != "main" || branch.Commit.SHA != strings.Repeat("a", 40) {
		t.Fatalf("branch: %d %s", a.Status, a.Body)
	}
}

func TestETag(t *testing.T) {
	s, ts := fixture(t)
	path := "/repos/example/infra/branches/main"

	first := get(t, ts, path)
	etag := first.Header.Get("ETag")
	if first.Status != 200 || etag == "" {
		t.Fatalf("first: %d, ETag %q", first.Status, etag)
	}

	again := do(t, ts, http.MethodGet, path, "", map[string]string{"If-None-Match": etag})
	if again.Status != 304 || len(again.Body) != 0 || again.Header.Get("ETag") != etag {
		t.Fatalf("matching If-None-Match: %d, body %q", again.Status, again.Body)
	}

	s.SetRepo("example/infra", Repo{Head: strings.Repeat("c", 40)})
	changed := do(t, ts, http.MethodGet, path, "", map[string]string{"If-None-Match": etag})
	if changed.Status != 200 || changed.Header.Get("ETag") == etag || changed.Header.Get("ETag") == "" {
		t.Fatalf("after the head moved: %d, ETag %q", changed.Status, changed.Header.Get("ETag"))
	}
}

func TestCommits(t *testing.T) {
	s, ts := fixture(t)
	head := strings.Repeat("a", 40)

	type commits []struct {
		SHA    string
		Commit struct {
			Message string
			Author  struct{ Name, Email, Date string }
			Commit  struct{ Name, Date string } `json:"committer"`
		}
	}
	var list commits

	a := get(t, ts, "/repos/example/infra/commits?sha=main&per_page=5")
	decode(t, a, &list)
	if a.Status != 200 || len(list) != 1 || list[0].SHA != head {
		t.Fatalf("no commits given: %d %s", a.Status, a.Body)
	}
	if list[0].Commit.Author.Name != "Ada Example" || list[0].Commit.Author.Email != "ada@example.com" || list[0].Commit.Message != "Change files\n\nDetails" {
		t.Errorf("default commit: %s", a.Body)
	}
	if want := epoch.Add(-time.Hour).Format(time.RFC3339); list[0].Commit.Author.Date != want {
		t.Errorf("default author date %s, want %s", list[0].Commit.Author.Date, want)
	}

	landed := time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)
	s.SetRepo("example/infra", Repo{Files: files, Commits: []Commit{
		{SHA: strings.Repeat("1", 40), Author: "Grace Example", CommittedAt: landed, AuthoredAt: landed.Add(-72 * time.Hour)},
		{SHA: strings.Repeat("2", 40), Message: "Older"},
	}})

	list = nil
	a = get(t, ts, "/repos/example/infra/commits?per_page=30")
	decode(t, a, &list)
	if len(list) != 2 || list[0].SHA != strings.Repeat("1", 40) || list[1].SHA != strings.Repeat("2", 40) {
		t.Fatalf("commits: %s", a.Body)
	}
	if list[0].Commit.Commit.Date != landed.Format(time.RFC3339) || list[0].Commit.Author.Date != landed.Add(-72*time.Hour).Format(time.RFC3339) || list[0].Commit.Author.Name != "Grace Example" {
		t.Errorf("dates and author: %s", a.Body)
	}
	if list[1].Commit.Message != "Older" || list[1].Commit.Commit.Date != epoch.Add(-2*time.Hour).Format(time.RFC3339) {
		t.Errorf("second commit defaults: %s", a.Body)
	}

	list = nil
	a = get(t, ts, "/repos/example/infra/commits?per_page=1")
	decode(t, a, &list)
	if len(list) != 1 || list[0].SHA != strings.Repeat("1", 40) {
		t.Fatalf("per_page=1: %s", a.Body)
	}
	if link := a.Header.Get("Link"); !strings.Contains(link, `rel="next"`) || !strings.Contains(link, "page=2") {
		t.Errorf("Link = %q", link)
	}
}

func TestInstallationToken(t *testing.T) {
	_, ts := fixture(t)
	a := do(t, ts, http.MethodPost, "/app/installations/42/access_tokens", "", nil)
	var out struct {
		Token     string
		ExpiresAt time.Time `json:"expires_at"`
	}
	decode(t, a, &out)
	if a.Status != 201 || out.Token != "ghs_test" || !out.ExpiresAt.Equal(epoch.Add(time.Hour)) {
		t.Fatalf("token: %d %s", a.Status, a.Body)
	}
	if a := get(t, ts, "/app/installations/42/access_tokens"); a.Status != 404 {
		t.Errorf("GET of the token route: %d", a.Status)
	}
}

func TestNeedsAuthorization(t *testing.T) {
	_, ts := fixture(t)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/repos/example/infra/branches/main", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var body struct{ Message, Status string }
	if err := json.Unmarshal(b, &body); err != nil || res.StatusCode != 401 || body.Message != "Bad credentials" || body.Status != "401" {
		t.Fatalf("without Authorization: %d %s", res.StatusCode, b)
	}
}

func TestTokens(t *testing.T) {
	s, ts := fixture(t)
	branch := "/repos/example/infra/branches/main"
	as := func(method, path, auth string) int {
		return do(t, ts, method, path, "", map[string]string{"Authorization": auth}).Status
	}

	if got := as("GET", branch, "Bearer eyJhbGciOiJSUzI1NiJ9.app.jwt"); got != 401 {
		t.Errorf("the App's JWT on a repository route: %d", got)
	}
	if got := as("GET", branch, "Bearer ghp_personal"); got != 401 {
		t.Errorf("an unknown token on a repository route: %d", got)
	}
	if got := as("GET", branch, "token ghs_test"); got != 200 {
		t.Errorf("the issued token: %d", got)
	}
	if got := as("POST", "/app/installations/1/access_tokens", "Bearer eyJ.app.jwt"); got != 201 {
		t.Errorf("a JWT on the installation-token route: %d", got)
	}
	if got := as("POST", "/app/installations/1/access_tokens", ""); got != 401 {
		t.Errorf("no credentials on the installation-token route: %d", got)
	}

	s.PersonalToken = "ghp_personal"
	if got := as("GET", branch, "Bearer ghp_personal"); got != 200 {
		t.Errorf("the personal token once configured: %d", got)
	}
	if got := as("GET", branch, "Bearer ghs_test"); got != 200 {
		t.Errorf("the issued token beside it: %d", got)
	}
}

func TestUnknownIs404(t *testing.T) {
	s, ts := fixture(t)
	for _, path := range []string{
		"/repos/example/other/branches/main",
		"/repos/example/infra/branches/nope",
		"/repos/example/infra/nothing",
		"/elsewhere",
	} {
		a := get(t, ts, path)
		var body struct{ Message string }
		decode(t, a, &body)
		if a.Status != 404 || body.Message == "" {
			t.Errorf("%s: %d %s", path, a.Status, a.Body)
		}
	}
	s.RemoveRepo("example/infra")
	if a := get(t, ts, "/repos/example/infra/branches/main"); a.Status != 404 || strings.TrimSpace(string(a.Body)) != `{"message":"Not Found"}` {
		t.Errorf("removed repository: %d %s", a.Status, a.Body)
	}
}

func TestRateLimitHeaders(t *testing.T) {
	_, ts := fixture(t)
	a := get(t, ts, "/repos/example/infra/branches/main")
	if a.Header.Get("X-RateLimit-Limit") != "5000" || a.Header.Get("X-RateLimit-Remaining") != "4999" || a.Header.Get("X-RateLimit-Reset") != strconv.FormatInt(epoch.Add(time.Hour).Unix(), 10) {
		t.Errorf("headers: %v", a.Header)
	}
	if ct := a.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestNotModifiedIsNotCounted(t *testing.T) {
	s, ts := fixture(t)
	path := "/repos/example/infra/branches/main"
	first := get(t, ts, path)
	etag := first.Header.Get("ETag")
	if first.Header.Get("X-RateLimit-Remaining") != "4999" {
		t.Fatalf("first: %v", first.Header)
	}
	cached := do(t, ts, http.MethodGet, path, "", map[string]string{"If-None-Match": etag})
	if cached.Status != 304 || cached.Header.Get("X-RateLimit-Remaining") != "4999" || cached.Header.Get("X-RateLimit-Used") != "1" {
		t.Fatalf("304: %d %v", cached.Status, cached.Header)
	}
	if next := get(t, ts, path); next.Header.Get("X-RateLimit-Remaining") != "4998" {
		t.Errorf("after a 200: %v", next.Header)
	}
	if n := len(s.Requests()); n != 3 {
		t.Errorf("Requests records every request, 304 included: %d", n)
	}
}

func TestFailAndRequests(t *testing.T) {
	s, ts := fixture(t)
	var seen []Request
	s.OnRequest = func(r Request) { seen = append(seen, r) }
	prefix := "/repos/example/infra/branches/"
	s.Fail("GET", prefix, Response{Status: 502, Body: `{"message":"Bad Gateway"}`, Header: map[string]string{"Retry-After": "7"}, Times: 1})

	first := get(t, ts, prefix+"main")
	if first.Status != 502 || string(first.Body) != `{"message":"Bad Gateway"}` || first.Header.Get("Retry-After") != "7" {
		t.Fatalf("first: %d %s %v", first.Status, first.Body, first.Header)
	}
	if second := get(t, ts, prefix+"main"); second.Status != 200 {
		t.Fatalf("second: %d %s", second.Status, second.Body)
	}
	if n := s.Count("GET", prefix); n != 2 {
		t.Errorf("Count = %d, want 2", n)
	}
	if len(seen) != 2 || seen[0].Path != prefix+"main" || seen[0].Method != "GET" {
		t.Errorf("OnRequest saw %+v", seen)
	}
	if reqs := s.Requests(); len(reqs) != 2 || reqs[0].Header.Get("Authorization") != "Bearer ghs_test" {
		t.Errorf("Requests = %+v", reqs)
	}

	s.Fail("GET", prefix, Response{Status: 403})
	get(t, ts, prefix+"main")
	if a := get(t, ts, prefix+"main"); a.Status != 403 {
		t.Errorf("Times 0 should repeat: %d", a.Status)
	}
	s.Clear()
	if a := get(t, ts, prefix+"main"); a.Status != 200 {
		t.Errorf("after Clear: %d", a.Status)
	}
}

func TestRecordsPostBody(t *testing.T) {
	s, ts := fixture(t)
	do(t, ts, http.MethodPost, "/app/installations/1/access_tokens", `{"repositories":["infra"]}`, nil)
	reqs := s.Requests()
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"repositories":["infra"]`) {
		t.Fatalf("Requests = %+v", reqs)
	}
}
