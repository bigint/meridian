package githubtest

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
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

// fixture is a fake holding example/infra from the fixture directory, with the
// clock stopped, and a server in front of it.
func fixture(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	files, err := FilesFromDir(InfraDir(t))
	if err != nil {
		t.Fatal(err)
	}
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

func TestBranchTreeAndBlob(t *testing.T) {
	_, ts := fixture(t)
	head := strings.Repeat("a", 40)

	a := get(t, ts, "/repos/example/infra/branches/main")
	var branch struct {
		Name   string
		Commit struct{ SHA string }
	}
	decode(t, a, &branch)
	if a.Status != 200 || branch.Name != "main" || branch.Commit.SHA != head {
		t.Fatalf("branch: %d %s", a.Status, a.Body)
	}

	a = get(t, ts, "/repos/example/infra/git/trees/"+head+"?recursive=true")
	var tree struct {
		SHA       string
		Truncated bool
		Tree      []struct {
			Path, Type, Mode, SHA string
			Size                  int
		}
	}
	decode(t, a, &tree)
	if a.Status != 200 || tree.SHA != head || tree.Truncated || len(tree.Tree) != 10 {
		t.Fatalf("tree: %d %s", a.Status, a.Body)
	}
	files, err := FilesFromDir(InfraDir(t))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	dirs := map[string]string{}
	for _, e := range tree.Tree {
		if e.Type == "tree" {
			if e.Mode != "040000" || len(e.SHA) != 40 {
				t.Errorf("directory entry %+v", e)
			}
			dirs[e.Path] = e.SHA
			continue
		}
		content := files[e.Path]
		if e.Type != "blob" || e.Mode != "100644" || e.SHA != BlobSHA(content) || e.Size != len(content) {
			t.Errorf("entry %+v does not describe %q", e, e.Path)
		}
		seen[e.Path] = e.SHA
	}
	if len(seen) != 8 || len(dirs) != 2 || dirs[".kamal"] == "" || dirs["deploy"] == "" {
		t.Errorf("blobs %d, directories %v", len(seen), dirs)
	}
	if _, ok := seen[".kamal/secrets"]; !ok {
		t.Errorf("tree lacks .kamal/secrets: %v", seen)
	}

	a = get(t, ts, "/repos/example/infra/git/blobs/"+seen["deploy/web.production.version"])
	var blob struct {
		Content, Encoding, SHA string
		Size                   int
	}
	decode(t, a, &blob)
	text, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
	if a.Status != 200 || err != nil || string(text) != "v42\n" || blob.Encoding != "base64" || blob.Size != 4 {
		t.Fatalf("blob: %d %s (%v)", a.Status, a.Body, err)
	}

	if got := BlobSHA(""); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Errorf("BlobSHA(\"\") = %s", got)
	}
}

func TestTreeOnlyForHead(t *testing.T) {
	_, ts := fixture(t)
	if a := get(t, ts, "/repos/example/infra/git/trees/"+strings.Repeat("b", 40)+"?recursive=true"); a.Status != 404 {
		t.Fatalf("tree of another SHA: %d %s", a.Status, a.Body)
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
	path := "deploy/web.production.version"

	type commits []struct {
		SHA    string
		Commit struct {
			Message string
			Author  struct{ Name, Email, Date string }
			Commit  struct{ Name, Date string } `json:"committer"`
		}
	}
	var list commits

	a := get(t, ts, "/repos/example/infra/commits?sha=main&path="+path+"&per_page=5")
	decode(t, a, &list)
	sum := sha1.Sum([]byte(head + path))
	if a.Status != 200 || len(list) != 1 || list[0].SHA != hex.EncodeToString(sum[:]) {
		t.Fatalf("no history: %d %s", a.Status, a.Body)
	}
	if list[0].Commit.Author.Name != "Ada Example" || list[0].Commit.Author.Email != "ada@example.com" || list[0].Commit.Message != "Change "+path+"\n\nDetails" {
		t.Errorf("default commit: %s", a.Body)
	}
	if want := epoch.Add(-time.Hour).Format(time.RFC3339); list[0].Commit.Author.Date != want {
		t.Errorf("default author date %s, want %s", list[0].Commit.Author.Date, want)
	}

	landed := time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)
	files, _ := FilesFromDir(InfraDir(t))
	s.SetRepo("example/infra", Repo{Files: files, History: map[string][]Commit{
		path: {
			{SHA: strings.Repeat("1", 40), Content: "v42\n", Author: "Grace Example", CommittedAt: landed, AuthoredAt: landed.Add(-72 * time.Hour)},
			{SHA: strings.Repeat("2", 40), Content: "v41\n", Message: "Older"},
		},
	}})

	list = nil
	a = get(t, ts, "/repos/example/infra/commits?path="+path+"&per_page=30")
	decode(t, a, &list)
	if len(list) != 2 || list[0].SHA != strings.Repeat("1", 40) || list[1].SHA != strings.Repeat("2", 40) {
		t.Fatalf("history: %s", a.Body)
	}
	if list[0].Commit.Commit.Date != landed.Format(time.RFC3339) || list[0].Commit.Author.Date != landed.Add(-72*time.Hour).Format(time.RFC3339) || list[0].Commit.Author.Name != "Grace Example" {
		t.Errorf("dates and author: %s", a.Body)
	}
	if list[1].Commit.Message != "Older" || list[1].Commit.Commit.Date != epoch.Add(-2*time.Hour).Format(time.RFC3339) {
		t.Errorf("second commit defaults: %s", a.Body)
	}

	list = nil
	a = get(t, ts, "/repos/example/infra/commits?path="+path+"&per_page=1")
	decode(t, a, &list)
	if len(list) != 1 || list[0].SHA != strings.Repeat("1", 40) {
		t.Fatalf("per_page=1: %s", a.Body)
	}
	if link := a.Header.Get("Link"); !strings.Contains(link, `rel="next"`) || !strings.Contains(link, "page=2") {
		t.Errorf("Link = %q", link)
	}

	a = get(t, ts, "/repos/example/infra/commits?path=deploy/gone.yml")
	if a.Status != 200 || strings.TrimSpace(string(a.Body)) != "[]" {
		t.Errorf("a path GitHub has never seen: %d %s", a.Status, a.Body)
	}
}

func TestGraphQL(t *testing.T) {
	s, ts := fixture(t)
	path := "deploy/web.production.version"
	files, _ := FilesFromDir(InfraDir(t))
	s.SetRepo("example/infra", Repo{Files: files, History: map[string][]Commit{
		path: {
			{SHA: strings.Repeat("1", 40), Content: "v41\n"},
			{SHA: strings.Repeat("2", 40), Missing: true},
		},
	}})

	query := func(owner, name string, vars map[string]string) answer {
		v := map[string]string{"owner": owner, "name": name}
		for k, x := range vars {
			v[k] = x
		}
		var fields []string
		for k := range v {
			if strings.HasPrefix(k, "e") {
				fields = append(fields, "f"+k[1:]+": object(expression: $"+k+") { ... on Blob { text } }")
			}
		}
		text := "query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { " + strings.Join(fields, " ") + " } }"
		if q, ok := vars["query"]; ok {
			text = q
			delete(v, "query")
		}
		body, _ := json.Marshal(map[string]any{"query": text, "variables": v})
		return do(t, ts, http.MethodPost, "/graphql", string(body), nil)
	}

	a := query("example", "infra", map[string]string{
		"e0": strings.Repeat("1", 40) + ":" + path,
		"e1": strings.Repeat("2", 40) + ":" + path,
		"e2": strings.Repeat("a", 40) + ":" + path,
		"e3": strings.Repeat("a", 40) + ":nope.yml",
	})
	var out struct {
		Data struct {
			Repository map[string]*struct{ Text string }
		}
		Errors []struct{ Message string }
	}
	decode(t, a, &out)
	repo := out.Data.Repository
	if a.Status != 200 || len(out.Errors) != 0 || len(repo) != 4 {
		t.Fatalf("graphql: %d %s", a.Status, a.Body)
	}
	if repo["f0"] == nil || repo["f0"].Text != "v41\n" {
		t.Errorf("f0 = %+v", repo["f0"])
	}
	if v, ok := repo["f1"]; !ok || v != nil {
		t.Errorf("f1 should be null, got %+v (present %v)", v, ok)
	}
	if repo["f2"] == nil || repo["f2"].Text != "v42\n" {
		t.Errorf("f2 = %+v", repo["f2"])
	}
	if v, ok := repo["f3"]; !ok || v != nil {
		t.Errorf("f3 should be null, got %+v", v)
	}

	for _, bad := range []string{"{ viewer { login } }", "query { repository(owner: \"a\", name: \"b\") { g0: object(expression: $e0) { ... on Blob { text } } } }"} {
		a = query("example", "infra", map[string]string{"e0": "x:y", "query": bad})
		if a.Status != 200 || !strings.Contains(string(a.Body), `"errors":[{"message"`) || strings.Contains(string(a.Body), `"data"`) {
			t.Errorf("bad query %q: %d %s", bad, a.Status, a.Body)
		}
	}

	a = query("example", "other", map[string]string{"e0": "x:y"})
	out.Data.Repository, out.Errors = nil, nil
	decode(t, a, &out)
	if a.Status != 200 || out.Data.Repository != nil || len(out.Errors) != 1 || out.Errors[0].Message != "Could not resolve to a Repository" {
		t.Fatalf("another repository: %d %s", a.Status, a.Body)
	}
}

func TestWorkflowRuns(t *testing.T) {
	s, ts := fixture(t)
	passed := "success"
	started := epoch.Add(-time.Hour)
	s.SetRepo("example/infra", Repo{Runs: []Run{
		{ID: 2, Path: ".github/workflows/ci.yml", HeadSHA: strings.Repeat("a", 40), HeadBranch: "main", Event: "push", Status: "completed", Conclusion: &passed, RunAttempt: 1, RunStartedAt: &started, UpdatedAt: epoch},
		{ID: 1, Path: ".github/workflows/ci.yml", HeadBranch: "main", Event: "push", Status: "in_progress", UpdatedAt: epoch},
		{ID: 9, HeadBranch: "other", Status: "queued", UpdatedAt: epoch},
	}})

	a := get(t, ts, "/repos/example/infra/actions/runs?branch=main&per_page=20")
	var out struct {
		TotalCount   int   `json:"total_count"`
		WorkflowRuns []Run `json:"workflow_runs"`
	}
	decode(t, a, &out)
	if a.Status != 200 || out.TotalCount != 2 || len(out.WorkflowRuns) != 2 || out.WorkflowRuns[0].ID != 2 {
		t.Fatalf("runs: %d %s", a.Status, a.Body)
	}
	if c := out.WorkflowRuns[0].Conclusion; c == nil || *c != "success" {
		t.Errorf("conclusion: %s", a.Body)
	}
	if out.WorkflowRuns[1].Conclusion != nil || out.WorkflowRuns[1].RunStartedAt != nil || !strings.Contains(string(a.Body), `"conclusion":null`) {
		t.Errorf("an unfinished run: %s", a.Body)
	}

	a = get(t, ts, "/repos/example/infra/actions/runs?branch=main&per_page=1")
	out.WorkflowRuns = nil
	decode(t, a, &out)
	if out.TotalCount != 2 || len(out.WorkflowRuns) != 1 {
		t.Errorf("per_page=1: %s", a.Body)
	}

	s.SetRepo("example/infra", Repo{})
	a = get(t, ts, "/repos/example/infra/actions/runs")
	if !strings.Contains(string(a.Body), `"workflow_runs":[]`) {
		t.Errorf("no runs should be an empty list: %s", a.Body)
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
	if got := as("POST", "/graphql", "Bearer eyJ.app.jwt"); got != 401 {
		t.Errorf("the App's JWT on GraphQL: %d", got)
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
		"/repos/example/infra/git/blobs/" + strings.Repeat("0", 40),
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
	do(t, ts, http.MethodPost, "/graphql", `{"query":"{}","variables":{"owner":"example","name":"infra"}}`, nil)
	reqs := s.Requests()
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"owner":"example"`) {
		t.Fatalf("Requests = %+v", reqs)
	}
}
