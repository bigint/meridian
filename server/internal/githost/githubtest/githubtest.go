// Package githubtest is a fake GitHub for tests: an http.Handler that serves
// fixture files as repositories, answering the reads Meridian makes (the
// branch, the tree, blobs, commits, workflow runs and GraphQL batches of files)
// in GitHub's shapes, so the real client runs against it. Writes, pull
// requests, secrets and dispatches are not served yet.
//
// It is test tooling: only tests and cmd/fake-github import it, and it is never
// part of the image.
package githubtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Repo is one repository: its default branch, the commit at its head, and what
// is in it.
type Repo struct {
	Branch    string              // default "main"
	Head      string              // default 40 "a"s
	Files     map[string]string   // path to content
	History   map[string][]Commit // path to its commits, newest first; "" is the branch's, else one commit at Head
	Runs      []Run               // workflow runs, newest first
	Truncated bool                // the tree says it was cut short

	fullName string // as SetRepo was given it
}

// Commit is one commit in a file's history.
type Commit struct {
	SHA         string
	Content     string    // what the file held at this commit
	Missing     bool      // the file was not there at this commit
	Author      string    // default "Ada Example"
	Message     string    // default "Change <path>\n\nDetails"
	AuthoredAt  time.Time // default: (index+1) hours before Now()
	CommittedAt time.Time // default: the same
}

// Run is a workflow run, in GitHub's workflow_run shape.
type Run struct {
	ID           int64      `json:"id"`
	Path         string     `json:"path"`
	HeadSHA      string     `json:"head_sha"`
	HeadBranch   string     `json:"head_branch"`
	Event        string     `json:"event"`
	Status       string     `json:"status"`
	Conclusion   *string    `json:"conclusion"`
	DisplayTitle string     `json:"display_title"`
	HTMLURL      string     `json:"html_url"`
	RunAttempt   int        `json:"run_attempt"`
	RunStartedAt *time.Time `json:"run_started_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Request is what the fake was asked, recorded before it answers.
type Request struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

// Response replaces the answer to the requests a Fail matches.
type Response struct {
	Status int // 0 answers 500
	Header map[string]string
	Body   string
	Times  int // 0: until Clear
}

type failure struct {
	method, prefix string
	response       Response
}

// Server is the fake. Its zero value is not usable; call New.
type Server struct {
	Now       func() time.Time // default time.Now
	OnRequest func(Request)    // called before each answer, without the server's lock held

	// PersonalToken, when set, is also accepted on repository and GraphQL
	// requests, for a client in token mode. The token the fake issues,
	// IssuedToken, is always accepted.
	PersonalToken string

	mu       sync.Mutex
	repos    map[string]Repo
	failures []*failure
	requests []Request
	used     int // answers that count against the rate limit: every one but 304
}

const (
	zeroSHA        = "0000000000000000000000000000000000000000"
	rateLimit      = 5000
	defaultPerPage = 30
	maxPerPage     = 100
	commitEmail    = "ada@example.com"
	defaultAuthor  = "Ada Example"
	jsonType       = "application/json; charset=utf-8"

	// codeloadPrefix is where tarball redirects point: pre-signed, so no
	// credentials are asked for, as on GitHub's codeload host.
	codeloadPrefix = "/_codeload/"

	// IssuedToken is the installation token the fake hands out.
	IssuedToken = "ghs_test"

	// InstallationID is the one installation of the App the fake knows: it
	// holds every repository.
	InstallationID = 1
)

// New returns a fake holding no repositories.
func New() *Server {
	return &Server{Now: time.Now, repos: map[string]Repo{}}
}

// SetRepo replaces the repository fullName ("owner/name"), as GitHub names it
// without regard to case.
func (s *Server) SetRepo(fullName string, repo Repo) {
	if repo.Branch == "" {
		repo.Branch = "main"
	}
	if repo.Head == "" {
		repo.Head = strings.Repeat("a", 40)
	}
	repo.Files = cloneMap(repo.Files)
	history := make(map[string][]Commit, len(repo.History))
	for path, commits := range repo.History {
		history[path] = append([]Commit(nil), commits...)
	}
	repo.History = history
	repo.Runs = append([]Run(nil), repo.Runs...)
	repo.fullName = fullName

	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos[strings.ToLower(fullName)] = repo
}

// Repo is the repository fullName as the fake holds it.
func (s *Server) Repo(fullName string) (Repo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.repos[strings.ToLower(fullName)]
	return r, ok
}

// RemoveRepo makes GitHub forget the repository: every request for it is 404.
func (s *Server) RemoveRepo(fullName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.repos, strings.ToLower(fullName))
}

// Fail answers requests of the method (empty: any) whose path starts with
// pathPrefix with r, instead of what they would get. The first Fail that
// matches answers; it stops after r.Times answers, or stays until Clear.
func (s *Server) Fail(method, pathPrefix string, r Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, &failure{method: method, prefix: pathPrefix, response: r})
}

// Clear forgets every Fail.
func (s *Server) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = nil
}

// Requests is every request so far, failed ones too, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Count is how many requests so far were of the method (empty: any) with a
// path that starts with pathPrefix.
func (s *Server) Count(method, pathPrefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.requests {
		if (method == "" || r.Method == method) && strings.HasPrefix(r.Path, pathPrefix) {
			n++
		}
	}
	return n
}

// FilesFromDir reads every file under dir, dotfiles included, by its slash
// separated path relative to dir.
func FilesFromDir(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}
	return files, nil
}

// InfraDir is the absolute path of server/testdata/infra, found from the
// test's working directory upward.
func InfraDir(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "testdata", "infra")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's working directory")
		}
		dir = parent
	}
}

// BlobSHA is git's object name for a blob: sha1("blob <len>\x00<content>").
func BlobSHA(content string) string {
	sum := sha1.Sum([]byte("blob " + strconv.Itoa(len(content)) + "\x00" + content))
	return hex.EncodeToString(sum[:])
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ServeHTTP records the request, then answers it: a matching Fail first, then
// 401 without credentials, then the route.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req := Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body}

	s.mu.Lock()
	s.requests = append(s.requests, req)
	failed := s.takeFailure(req)
	onRequest := s.OnRequest
	s.mu.Unlock()
	if onRequest != nil {
		onRequest(req)
	}

	now := s.Now()
	w = &rateWriter{ResponseWriter: w, s: s, now: now}
	w.Header().Set("Content-Type", jsonType)

	switch {
	case failed != nil:
		for k, v := range failed.Header {
			w.Header().Set(k, v)
		}
		status := failed.Status
		if status == 0 {
			status = http.StatusInternalServerError
		}
		w.WriteHeader(status)
		io.WriteString(w, failed.Body)
	case strings.HasPrefix(r.URL.Path, codeloadPrefix):
		s.codeload(w, r)
	case !s.authorized(r):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials", "documentation_url": "https://docs.github.com/rest", "status": "401"})
	default:
		s.route(w, r, req, now)
	}
}

// rateWriter adds GitHub's rate-limit headers as the status is written. A 304
// carries them but is not counted, so a client's saving by ETag shows.
type rateWriter struct {
	http.ResponseWriter
	s    *Server
	now  time.Time
	sent bool
}

func (w *rateWriter) WriteHeader(status int) {
	if !w.sent {
		w.sent = true
		w.s.mu.Lock()
		if status != http.StatusNotModified {
			w.s.used++
		}
		used := w.s.used
		w.s.mu.Unlock()
		h := w.Header()
		setDefault(h, "X-RateLimit-Limit", strconv.Itoa(rateLimit))
		setDefault(h, "X-RateLimit-Remaining", strconv.Itoa(max(rateLimit-used, 0)))
		setDefault(h, "X-RateLimit-Used", strconv.Itoa(min(used, rateLimit)))
		setDefault(h, "X-RateLimit-Reset", strconv.FormatInt(w.now.Add(time.Hour).Unix(), 10))
		setDefault(h, "X-RateLimit-Resource", "core")
	}
	w.ResponseWriter.WriteHeader(status)
}

// setDefault leaves a header a Fail set.
func setDefault(h http.Header, key, value string) {
	if h.Get(key) == "" {
		h.Set(key, value)
	}
}

func (w *rateWriter) Write(b []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// authorized: the installation-token route takes any bearer, the App's JWT. The
// rest take the token the fake issues, or PersonalToken when it is set.
func (s *Server) authorized(r *http.Request) bool {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if token == "" || (!strings.EqualFold(scheme, "Bearer") && !strings.EqualFold(scheme, "token")) {
		return false
	}
	if installationToken.MatchString(r.URL.Path) || r.URL.Path == "/app/installations" {
		return true
	}
	return token == IssuedToken || (s.PersonalToken != "" && token == s.PersonalToken)
}

// takeFailure is the Response of the first Fail that matches, counting it
// against its Times. Callers hold the lock.
func (s *Server) takeFailure(req Request) *Response {
	for i, f := range s.failures {
		if (f.method != "" && f.method != req.Method) || !strings.HasPrefix(req.Path, f.prefix) {
			continue
		}
		answer := f.response
		if answer.Times > 0 {
			if f.response.Times--; f.response.Times == 0 {
				s.failures = append(s.failures[:i:i], s.failures[i+1:]...)
			}
		}
		return &answer
	}
	return nil
}

var installationToken = regexp.MustCompile(`^/app/installations/[^/]+/access_tokens$`)

func (s *Server) route(w http.ResponseWriter, r *http.Request, req Request, now time.Time) {
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && installationToken.MatchString(path):
		writeJSON(w, http.StatusCreated, map[string]any{"token": IssuedToken, "expires_at": now.Add(time.Hour).UTC().Format(time.RFC3339)})
		return
	case r.Method == http.MethodPost && path == "/graphql":
		s.graphql(w, req.Body)
		return
	case r.Method != http.MethodGet:
		notFound(w)
		return
	case path == "/app/installations":
		getJSON(w, r, []map[string]any{{"id": InstallationID, "account": map[string]any{"login": "acme"}}})
		return
	case path == "/installation/repositories":
		page, total := paginate(w, r, s.repoList())
		getJSON(w, r, map[string]any{"total_count": total, "repositories": page})
		return
	case path == "/user/repos":
		page, _ := paginate(w, r, s.repoList())
		getJSON(w, r, page)
		return
	}

	// /repos/{owner}/{name}[/{rest...}]
	parts := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 4)
	if len(parts) == 3 && parts[0] == "repos" {
		parts = append(parts, "")
	}
	if len(parts) < 4 || parts[0] != "repos" {
		notFound(w)
		return
	}
	s.mu.Lock()
	repo, ok := s.repos[strings.ToLower(parts[1]+"/"+parts[2])]
	s.mu.Unlock()
	if !ok {
		notFound(w)
		return
	}
	rest := parts[3]

	switch {
	case rest == "":
		getJSON(w, r, map[string]any{"full_name": parts[1] + "/" + parts[2], "name": parts[2], "default_branch": repo.Branch})
	case strings.HasPrefix(rest, "tarball/"):
		ref := strings.TrimPrefix(rest, "tarball/")
		if ref != repo.Head && ref != repo.Branch {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		http.Redirect(w, r, codeloadPrefix+parts[1]+"/"+parts[2]+"/tar.gz/"+repo.Head, http.StatusFound)
	case rest == "branches":
		page, _ := paginate(w, r, []map[string]any{{"name": repo.Branch, "commit": map[string]string{"sha": repo.Head}}})
		getJSON(w, r, page)
	case strings.HasPrefix(rest, "branches/"):
		branch := strings.TrimPrefix(rest, "branches/")
		if branch != repo.Branch {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Branch not found"})
			return
		}
		getJSON(w, r, map[string]any{"name": repo.Branch, "commit": map[string]string{"sha": repo.Head}})
	case strings.HasPrefix(rest, "git/trees/"):
		if strings.TrimPrefix(rest, "git/trees/") != repo.Head {
			notFound(w)
			return
		}
		getJSON(w, r, treeOf(repo))
	case strings.HasPrefix(rest, "git/blobs/"):
		content, ok := blobOf(repo, strings.TrimPrefix(rest, "git/blobs/"))
		if !ok {
			notFound(w)
			return
		}
		getJSON(w, r, map[string]any{"content": wrapBase64(content), "encoding": "base64", "sha": BlobSHA(content), "size": len(content)})
	case rest == "commits":
		s.commits(w, r, repo, now)
	case rest == "actions/runs":
		runs(w, r, repo)
	default:
		notFound(w)
	}
}

// repoList is every repository in GitHub's short shape, by name.
func (s *Server) repoList() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.repos))
	for name := range s.repos {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		repo := s.repos[name]
		_, short, _ := strings.Cut(repo.fullName, "/")
		out = append(out, map[string]any{"full_name": repo.fullName, "name": short, "default_branch": repo.Branch, "private": true})
	}
	return out
}

// codeload serves a commit's files as a gzip tar wrapped in
// owner-repo-<sha7>/, as GitHub's codeload host does.
func (s *Server) codeload(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, codeloadPrefix), "/")
	if len(parts) != 4 || parts[2] != "tar.gz" {
		notFound(w)
		return
	}
	s.mu.Lock()
	repo, ok := s.repos[strings.ToLower(parts[0]+"/"+parts[1])]
	s.mu.Unlock()
	if !ok || parts[3] != repo.Head {
		notFound(w)
		return
	}
	root := parts[0] + "-" + parts[1] + "-" + repo.Head[:7] + "/"
	paths := make([]string, 0, len(repo.Files))
	for path := range repo.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: root, Mode: 0o755})
	for _, path := range paths {
		content := repo.Files[path]
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: root + path, Mode: 0o644, Size: int64(len(content))})
		io.WriteString(tw, content)
	}
	tw.Close()
	zw.Close()
	w.Header().Set("Content-Type", "application/x-gzip")
	w.WriteHeader(http.StatusOK)
	w.Write(buf.Bytes())
}

func treeOf(repo Repo) map[string]any {
	paths := make([]string, 0, len(repo.Files))
	for path := range repo.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	entries := make([]map[string]any, 0, len(paths))
	dirs := map[string]bool{}
	for _, path := range paths {
		content := repo.Files[path]
		entries = append(entries, map[string]any{"path": path, "type": "blob", "mode": "100644", "sha": BlobSHA(content), "size": len(content)})
		for dir := filepath.ToSlash(filepath.Dir(path)); dir != "." && !dirs[dir]; dir = filepath.ToSlash(filepath.Dir(dir)) {
			dirs[dir] = true
			sum := sha1.Sum([]byte("tree\x00" + dir))
			entries = append(entries, map[string]any{"path": dir, "type": "tree", "mode": "040000", "sha": hex.EncodeToString(sum[:])})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i]["path"].(string) < entries[j]["path"].(string) })
	return map[string]any{"sha": repo.Head, "tree": entries, "truncated": repo.Truncated}
}

// blobOf finds a blob by its SHA among the files at the head and the content
// at every commit of the histories.
func blobOf(repo Repo, sha string) (string, bool) {
	for _, content := range repo.Files {
		if BlobSHA(content) == sha {
			return content, true
		}
	}
	for _, commits := range repo.History {
		for _, c := range commits {
			if !c.Missing && BlobSHA(c.Content) == sha {
				return c.Content, true
			}
		}
	}
	return "", false
}

// wrapBase64 encodes as GitHub does: lines of 60 characters, each ended by a
// newline.
func wrapBase64(content string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	var b strings.Builder
	for len(encoded) > 60 {
		b.WriteString(encoded[:60] + "\n")
		encoded = encoded[60:]
	}
	if encoded != "" {
		b.WriteString(encoded + "\n")
	}
	return b.String()
}

func (s *Server) commits(w http.ResponseWriter, r *http.Request, repo Repo, now time.Time) {
	path := r.URL.Query().Get("path")
	history, ok := repo.History[path]
	switch {
	case ok:
	case path == "":
		history = []Commit{{SHA: repo.Head, Message: "Change files\n\nDetails"}}
	default:
		// A path nothing ever touched has no commits, as GitHub lists it.
		if _, exists := repo.Files[path]; exists {
			sum := sha1.Sum([]byte(repo.Head + path))
			history = []Commit{{SHA: hex.EncodeToString(sum[:])}}
		}
	}

	out := make([]map[string]any, 0, len(history))
	for i, c := range history {
		author := firstNonEmpty(c.Author, defaultAuthor)
		message := firstNonEmpty(c.Message, "Change "+path+"\n\nDetails")
		authored, committed := c.AuthoredAt, c.CommittedAt
		fallback := now.Add(-time.Duration(i+1) * time.Hour)
		if authored.IsZero() {
			authored = fallback
		}
		if committed.IsZero() {
			committed = fallback
		}
		out = append(out, map[string]any{
			"sha": c.SHA,
			"commit": map[string]any{
				"message":   message,
				"author":    map[string]any{"name": author, "email": commitEmail, "date": stamp(authored)},
				"committer": map[string]any{"name": author, "date": stamp(committed)},
			},
		})
	}
	page, _ := paginate(w, r, out)
	getJSON(w, r, page)
}

// runs answers the repository's workflow runs, filtered by the branch, event
// and status query parameters as GitHub does.
func runs(w http.ResponseWriter, r *http.Request, repo Repo) {
	q := r.URL.Query()
	matching := []Run{}
	for _, run := range repo.Runs {
		if (q.Get("branch") != "" && run.HeadBranch != q.Get("branch")) ||
			(q.Get("event") != "" && run.Event != q.Get("event")) ||
			(q.Get("status") != "" && run.Status != q.Get("status")) {
			continue
		}
		run.UpdatedAt = run.UpdatedAt.UTC().Truncate(time.Second)
		if run.RunStartedAt != nil {
			started := run.RunStartedAt.UTC().Truncate(time.Second)
			run.RunStartedAt = &started
		}
		matching = append(matching, run)
	}
	page, total := paginate(w, r, matching)
	getJSON(w, r, map[string]any{"total_count": total, "workflow_runs": page})
}

// paginate cuts items to the page the request asks for (page, per_page) and
// sets the Link header when there are other pages. It returns the page, never
// nil, and how many items there were.
func paginate[T any](w http.ResponseWriter, r *http.Request, items []T) ([]T, int) {
	q := r.URL.Query()
	perPage := atoi(q.Get("per_page"), defaultPerPage)
	perPage = min(max(perPage, 1), maxPerPage)
	page := max(atoi(q.Get("page"), 1), 1)
	last := max((len(items)+perPage-1)/perPage, 1)

	link := func(n int, rel string) string {
		values := r.URL.Query()
		values.Set("page", strconv.Itoa(n))
		u := url.URL{Scheme: "http", Host: r.Host, Path: r.URL.Path, RawQuery: values.Encode()}
		return fmt.Sprintf(`<%s>; rel="%s"`, u.String(), rel)
	}
	var links []string
	if page > 1 {
		links = append(links, link(page-1, "prev"))
	}
	if page < last {
		links = append(links, link(page+1, "next"), link(last, "last"))
	}
	if page > 1 {
		links = append(links, link(1, "first"))
	}
	if len(links) > 0 {
		w.Header().Set("Link", strings.Join(links, ", "))
	}

	start := min((page-1)*perPage, len(items))
	end := min(start+perPage, len(items))
	return append([]T{}, items[start:end]...), len(items)
}

func atoi(s string, fallback int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return fallback
}

var expressionVariable = regexp.MustCompile(`^e(\d+)$`)

// graphql answers the files batch GitHub::files_at sends: each variable e<N> is
// "<sha>:<path>" and f<N> is that file's {text}, or null.
func (s *Server) graphql(w http.ResponseWriter, body []byte) {
	var request struct {
		Query     *string        `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Problems parsing JSON"})
		return
	}
	if request.Query == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "A query attribute must be specified and must be a string."})
		return
	}
	if message := checkQuery(*request.Query, request.Variables); message != "" {
		writeJSON(w, http.StatusOK, map[string]any{"errors": []map[string]string{{"message": message}}})
		return
	}
	owner, _ := request.Variables["owner"].(string)
	name, _ := request.Variables["name"].(string)

	s.mu.Lock()
	repo, ok := s.repos[strings.ToLower(owner+"/"+name)]
	s.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"data":   map[string]any{"repository": nil},
			"errors": []map[string]any{{"type": "NOT_FOUND", "path": []string{"repository"}, "message": "Could not resolve to a Repository"}},
		})
		return
	}

	found := map[string]any{}
	for variable, value := range request.Variables {
		m := expressionVariable.FindStringSubmatch(variable)
		expression, isString := value.(string)
		if m == nil || !isString {
			continue
		}
		sha, path, _ := strings.Cut(expression, ":")
		if text, ok := fileAt(repo, sha, path); ok {
			found["f"+m[1]] = map[string]string{"text": text}
		} else {
			found["f"+m[1]] = nil
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"repository": found}})
}

// checkQuery reads the query as far as the fake answers it: a repository field
// and, for each e<N> variable, an f<N>: object(expression: $e<N>) selection.
// It returns the error GitHub would give, or "".
func checkQuery(query string, variables map[string]any) string {
	if !strings.Contains(query, "repository(") {
		return "Field 'repository' doesn't exist on type 'Query'"
	}
	for variable := range variables {
		m := expressionVariable.FindStringSubmatch(variable)
		if m == nil {
			continue
		}
		selection := regexp.MustCompile(`\bf` + m[1] + `\s*:\s*object\(\s*expression\s*:\s*\$` + variable + `\s*\)`)
		if !selection.MatchString(query) {
			return "Variable $" + variable + " is declared by anonymous query but not used"
		}
	}
	return ""
}

// fileAt is the text of path at the commit: that commit's content in the path's
// history, nothing where it is Missing, else the file at the head.
func fileAt(repo Repo, sha, path string) (string, bool) {
	for _, c := range repo.History[path] {
		if c.SHA == sha {
			return c.Content, !c.Missing
		}
	}
	text, ok := repo.Files[path]
	return text, ok
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(status)
	w.Write(append(body, '\n'))
}

// getJSON answers a GET with 200 and an ETag made from the body, or 304 with no
// body when If-None-Match names that ETag.
func getJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(body)
	etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write(append(body, '\n'))
}

// etagMatches compares weakly, as If-None-Match does.
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}
