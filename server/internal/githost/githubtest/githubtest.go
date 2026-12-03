// Package githubtest is a fake GitHub for tests: an http.Handler that serves
// fixture files as repositories, answering the reads Meridian makes (the
// App's installations and installation tokens, repositories, branches,
// commits and tarballs) in GitHub's shapes, so the real client runs against
// it.
//
// It is test tooling: only tests and cmd/fake-github import it, and it is never
// part of the image.
package githubtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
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
	"time"
)

// Repo is one repository: its default branch, the commit at its head, and what
// is in it.
type Repo struct {
	Branch  string            // default "main"
	Head    string            // default 40 "a"s
	Files   map[string]string // path to content
	Commits []Commit          // the branch's, newest first; default one commit at Head

	fullName string // as SetRepo was given it
}

// Commit is one commit on the branch.
type Commit struct {
	SHA         string
	Author      string    // default "Ada Example"
	Message     string    // default "Change files\n\nDetails"
	AuthoredAt  time.Time // default: (index+1) hours before Now()
	CommittedAt time.Time // default: the same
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

	// PersonalToken, when set, is also accepted on repository and listing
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
	repo.Commits = append([]Commit(nil), repo.Commits...)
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
	case rest == "commits":
		s.commits(w, r, repo, now)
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

func (s *Server) commits(w http.ResponseWriter, r *http.Request, repo Repo, now time.Time) {
	history := repo.Commits
	if len(history) == 0 {
		history = []Commit{{SHA: repo.Head}}
	}

	out := make([]map[string]any, 0, len(history))
	for i, c := range history {
		author := firstNonEmpty(c.Author, defaultAuthor)
		message := firstNonEmpty(c.Message, "Change files\n\nDetails")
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
