// Command fake-github serves directories and Git repositories as GitHub
// repositories, for the browser tests and the lab to run the real Meridian
// against. It is test tooling and never part of the image.
//
//	fake-github -addr 127.0.0.1:3190 -repo acme/hello=path/to/dir [-token t]
//
// Each -repo (repeatable) is owner/name=path. A path with a .git directory is
// read at its HEAD commit, with git; any other directory is read as it is,
// its head a hash of its files.
//
// Besides GitHub's reads (repositories, branches, commits, tarballs, the
// App's installations and installation tokens, and the token's own
// repositories), it answers the GitHub App manifest flow: POST
// /settings/apps/new with a manifest redirects to the manifest's redirect_url
// with a code, and POST /app-manifests/{code}/conversions makes the App. Its
// one installation holds every repository.
//
// POST /_fake/push?repo=owner/name[&message=m] reads the repository's path
// again. When the head moved, the branch's commits say so, and once an App
// was made the push is delivered to the App's webhook URL, signed with its
// secret. It answers {"head":…,"moved":…,"delivered":<status or 0>}.
//
// -state is a file that keeps the App across restarts.
//
// -token is a personal access token to accept besides the installation token
// the fake issues, for a Meridian run with GITHUB_TOKEN. It serves until it
// is signalled.
package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/githost/githubtest"
)

const shutdownTimeout = 5 * time.Second

// repos collects the -repo flags.
type repos []string

func (r *repos) String() string     { return strings.Join(*r, ",") }
func (r *repos) Set(v string) error { *r = append(*r, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fake-github", flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", "127.0.0.1:3190", "address to listen on")
	token := flags.String("token", "", "personal access token to accept besides the installation token the fake issues")
	state := flags.String("state", "", "file that keeps the App the manifest flow made, across restarts")
	var list repos
	flags.Var(&list, "repo", "owner/name=path to serve as a repository (repeatable)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	f, err := newFake(list, *token, *state)
	if err != nil {
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	}

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	}
	server := &http.Server{Handler: f, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	fmt.Fprintf(stdout, "fake-github listening on %s\n", listener.Addr())

	select {
	case err := <-served:
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	}
	return 0
}

// app is a GitHub App the manifest flow made.
type app struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	PEM           string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
	HookURL       string `json:"hook_url"`
}

// manifest is the part of a GitHub App manifest the fake reads.
type manifest struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	RedirectURL    string `json:"redirect_url"`
	HookAttributes struct {
		URL string `json:"url"`
	} `json:"hook_attributes"`
}

// fake is GitHub: the reads githubtest answers, plus the manifest flow and
// pushes.
type fake struct {
	gh    *githubtest.Server
	paths map[string]string // full name to path
	// statePath keeps the App, so a restarted fake still signs pushes for
	// the Meridian that made it; "" keeps it in memory.
	statePath string
	webhook   *http.Client

	mu        sync.Mutex
	manifests map[string]manifest // code to manifest
	app       *app
	nextID    int64
}

func newFake(specs []string, token, statePath string) (*fake, error) {
	f := &fake{
		gh: githubtest.New(), paths: map[string]string{}, manifests: map[string]manifest{}, nextID: 1000,
		// The webhook goes to Meridian, whose certificate is self-signed in
		// the lab: this is a test fake, so it isn't checked.
		webhook: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}},
	}
	f.gh.PersonalToken = token
	f.statePath = statePath
	if statePath != "" {
		raw, err := os.ReadFile(statePath)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		default:
			var a app
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, fmt.Errorf("%s: %w", statePath, err)
			}
			f.app, f.nextID = &a, a.ID
		}
	}
	for _, spec := range specs {
		name, path, ok := strings.Cut(spec, "=")
		if owner, repo, _ := strings.Cut(name, "/"); !ok || owner == "" || repo == "" || path == "" {
			return nil, fmt.Errorf("-repo %q is not owner/name=path", spec)
		}
		f.paths[name] = path
		if _, err := f.load(name, ""); err != nil {
			return nil, err
		}
	}
	return f, nil
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/settings/apps/new":
		f.newApp(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/app-manifests/") && strings.HasSuffix(r.URL.Path, "/conversions"):
		f.convert(w, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/app-manifests/"), "/conversions"))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/apps/"):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "Installed on every repository.\n")
	case r.Method == http.MethodPost && r.URL.Path == "/_fake/push":
		f.push(w, r)
	default:
		f.gh.ServeHTTP(w, r)
	}
}

// newApp is the form github.com shows for a manifest, already confirmed: it
// redirects to the manifest's redirect_url with a code and the state.
func (f *fake) newApp(w http.ResponseWriter, r *http.Request) {
	var m manifest
	if err := json.Unmarshal([]byte(r.FormValue("manifest")), &m); err != nil || m.RedirectURL == "" || m.Name == "" {
		http.Error(w, "the manifest isn't JSON with a name and a redirect_url", http.StatusUnprocessableEntity)
		return
	}
	code := randomHex(10)
	f.mu.Lock()
	f.manifests[code] = m
	f.mu.Unlock()
	to, err := url.Parse(m.RedirectURL)
	if err != nil {
		http.Error(w, "redirect_url isn't a URL", http.StatusUnprocessableEntity)
		return
	}
	q := to.Query()
	q.Set("code", code)
	if state := r.URL.Query().Get("state"); state != "" {
		q.Set("state", state)
	}
	to.RawQuery = q.Encode()
	http.Redirect(w, r, to.String(), http.StatusFound)
}

// convert trades a code for the App, once, as GitHub does.
func (f *fake) convert(w http.ResponseWriter, code string) {
	f.mu.Lock()
	m, ok := f.manifests[code]
	delete(f.manifests, code)
	f.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	f.mu.Lock()
	f.nextID++
	a := &app{ID: f.nextID, Slug: m.Name, Name: m.Name, PEM: string(keyPEM), WebhookSecret: randomHex(20), HookURL: m.HookAttributes.URL}
	f.app = a
	f.mu.Unlock()
	if f.statePath != "" {
		raw, _ := json.Marshal(a)
		if err := os.WriteFile(f.statePath, raw, 0o600); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusCreated, a)
}

// push reads the repository again and, when its head moved, delivers the
// push to the App's webhook.
func (f *fake) push(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("repo")
	if name == "" && len(f.paths) == 1 {
		for only := range f.paths {
			name = only
		}
	}
	before, ok := f.gh.Repo(name)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "no repository " + name})
		return
	}
	after, err := f.load(name, r.FormValue("message"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	moved := after.Head != before.Head
	delivered := 0
	if moved {
		if delivered, err = f.deliver(r.Context(), name, before, after); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"message": "webhook: " + err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"head": after.Head, "moved": moved, "delivered": delivered})
}

// deliver sends GitHub's push event to the App's webhook URL, signed with its
// secret: 0 when there is no App yet.
func (f *fake) deliver(ctx context.Context, name string, before, after githubtest.Repo) (int, error) {
	f.mu.Lock()
	a := f.app
	f.mu.Unlock()
	if a == nil || a.HookURL == "" {
		return 0, nil
	}
	message := after.History[""][0].Message
	body, err := json.Marshal(map[string]any{
		"ref": "refs/heads/" + after.Branch, "before": before.Head, "after": after.Head, "deleted": false,
		"repository":  map[string]any{"full_name": name},
		"head_commit": map[string]any{"id": after.Head, "message": message},
	})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.HookURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	mac := hmac.New(sha256.New, []byte(a.WebhookSecret))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-GitHub-Delivery", randomHex(16))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := f.webhook.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode, nil
}

// load reads the repository name from its path into the fake and returns
// it. message is the head commit's message for a plain directory.
func (f *fake) load(name, message string) (githubtest.Repo, error) {
	path := f.paths[name]
	var repo githubtest.Repo
	var err error
	if _, statErr := os.Stat(filepath.Join(path, ".git")); statErr == nil {
		repo, err = fromGit(path)
	} else {
		repo, err = fromDir(path, message)
	}
	if err != nil {
		return githubtest.Repo{}, err
	}
	f.gh.SetRepo(name, repo)
	return repo, nil
}

// fromDir is a plain directory: branch main, its head a hash of its files.
func fromDir(dir, message string) (githubtest.Repo, error) {
	files, err := githubtest.FilesFromDir(dir)
	if err != nil {
		return githubtest.Repo{}, err
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha1.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%s\x00%d\x00%s", p, len(files[p]), files[p])
	}
	head := hex.EncodeToString(h.Sum(nil))
	if message == "" {
		message = "Update " + strings.Join(paths, ", ")
	}
	return githubtest.Repo{Branch: "main", Head: head, Files: files, History: map[string][]githubtest.Commit{"": {{SHA: head, Message: message}}}}, nil
}

// fromGit is a Git repository at its HEAD: the checked-out branch, the
// commit and its message, and the files committed there.
func fromGit(dir string) (githubtest.Repo, error) {
	git := func(args ...string) ([]byte, error) {
		// The directory may belong to someone else, such as a volume in a
		// container: it is the fake's own fixture, so it is trusted.
		cmd := exec.Command("git", append([]string{"-c", "safe.directory=*", "-C", dir}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s in %s: %v: %s", strings.Join(args, " "), dir, err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return githubtest.Repo{}, err
	}
	branch, err := git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return githubtest.Repo{}, err
	}
	message, err := git("log", "-1", "--format=%B")
	if err != nil {
		return githubtest.Repo{}, err
	}
	archive, err := git("archive", "--format=tar", "HEAD")
	if err != nil {
		return githubtest.Repo{}, err
	}
	files := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return githubtest.Repo{}, fmt.Errorf("git archive in %s: %w", dir, err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			return githubtest.Repo{}, err
		}
		files[h.Name] = string(content)
	}
	sha := strings.TrimSpace(string(head))
	return githubtest.Repo{
		Branch: strings.TrimSpace(string(branch)), Head: sha, Files: files,
		History: map[string][]githubtest.Commit{"": {{SHA: sha, Message: strings.TrimSpace(string(message))}}},
	}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
