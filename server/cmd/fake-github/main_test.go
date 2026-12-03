package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// helloDir is a two-file Node app with no Dockerfile.
func helloDir(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "package.json", `{"name":"hello","scripts":{"start":"node server.js"}}`)
	write(t, dir, "server.js", `require("http").createServer((q,s)=>s.end("`+body+`")).listen(process.env.PORT)`)
	return dir
}

func start(t *testing.T, token string, specs ...string) (*fake, *httptest.Server) {
	t.Helper()
	f, err := newFake(specs, token, "")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	return f, ts
}

// untar is the tarball's files under its one top-level directory.
func untar(t *testing.T, r io.Reader) (string, map[string]string) {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	top, files := "", map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		first, rest, _ := strings.Cut(h.Name, "/")
		if top == "" {
			top = first
		} else if first != top {
			t.Fatalf("%s is outside the top-level directory %s", h.Name, top)
		}
		if h.Typeflag == tar.TypeReg {
			b, _ := io.ReadAll(tr)
			files[rest] = string(b)
		}
	}
	return top, files
}

func TestTokenModeReadsAndTarball(t *testing.T) {
	dir := helloDir(t, "one")
	_, ts := start(t, "pat", "acme/hello="+dir)
	ctx := context.Background()
	g := githost.NewGitHub(githost.Config{Token: "pat", APIURL: ts.URL + "/"}, time.Now)

	repos, err := g.Repos(ctx)
	if err != nil || !reflect.DeepEqual(repos, []githost.RepoInfo{{FullName: "acme/hello", DefaultBranch: "main", Private: true}}) {
		t.Fatalf("Repos = %+v, %v", repos, err)
	}
	repo := githost.Repo{FullName: "acme/hello", Branch: "main"}
	if b, err := g.Branches(ctx, repo); err != nil || !reflect.DeepEqual(b, []string{"main"}) {
		t.Fatalf("Branches = %v, %v", b, err)
	}
	head, err := g.HeadSHA(ctx, repo)
	if err != nil || len(head) != 40 {
		t.Fatalf("HeadSHA = %q, %v", head, err)
	}
	if cs, err := g.Commits(ctx, repo, "", 1); err != nil || len(cs) != 1 || cs[0].SHA != head || cs[0].Message == "" {
		t.Fatalf("Commits = %+v, %v", cs, err)
	}
	rc, err := g.Tarball(ctx, repo, head)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	top, files := untar(t, rc)
	if !strings.HasPrefix(top, "acme-hello-"+head[:7]) || len(files) != 2 || !strings.Contains(files["server.js"], `"one"`) {
		t.Fatalf("tarball %s holds %v", top, files)
	}

	bad := githost.NewGitHub(githost.Config{Token: "wrong", APIURL: ts.URL + "/"}, time.Now)
	if _, err := bad.Repos(ctx); err == nil {
		t.Fatal("a wrong token read the repositories")
	}
}

func TestAppFlowAndSignedPush(t *testing.T) {
	type delivery struct {
		event, sig string
		body       []byte
	}
	got := make(chan delivery, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- delivery{r.Header.Get("X-GitHub-Event"), r.Header.Get("X-Hub-Signature-256"), b}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hook.Close()

	dir := helloDir(t, "one")
	_, ts := start(t, "", "acme/hello="+dir)
	ctx := context.Background()

	// The browser posts Meridian's manifest to GitHub, which sends it back
	// to the callback with a code.
	m := github.Manifest("http://meridian.test", "meridian-test")
	m.HookAttributes.URL = hook.URL + "/github/webhook"
	raw, _ := json.Marshal(m)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.PostForm(ts.URL+"/settings/apps/new?state=s1", url.Values{"manifest": {string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || loc == nil || loc.Path != "/github/callback" || loc.Query().Get("state") != "s1" || loc.Query().Get("code") == "" {
		t.Fatalf("new app: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	app, err := github.Convert(ctx, http.DefaultClient, ts.URL+"/", loc.Query().Get("code"))
	if err != nil || app.Slug != "meridian-test" || app.WebhookSecret == "" {
		t.Fatalf("Convert = %+v, %v", app, err)
	}
	if _, err := github.Convert(ctx, http.DefaultClient, ts.URL+"/", loc.Query().Get("code")); err == nil {
		t.Fatal("a code converted twice")
	}

	g := githost.NewGitHub(githost.Config{AppID: strconv.FormatInt(app.ID, 10), PrivateKey: app.PrivateKey, APIURL: ts.URL + "/"}, time.Now)
	repos, err := g.Repos(ctx)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/hello" || repos[0].InstallationID == 0 {
		t.Fatalf("Repos = %+v, %v", repos, err)
	}
	repo := githost.Repo{FullName: "acme/hello", Branch: "main", InstallationID: repos[0].InstallationID}
	before, err := g.HeadSHA(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}

	// Nothing moved: no delivery.
	var answer struct {
		Head      string `json:"head"`
		Moved     bool   `json:"moved"`
		Delivered int    `json:"delivered"`
	}
	push := func(message string) {
		t.Helper()
		res, err := http.PostForm(ts.URL+"/_fake/push", url.Values{"repo": {"acme/hello"}, "message": {message}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if err := json.NewDecoder(res.Body).Decode(&answer); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("push: %d %v", res.StatusCode, err)
		}
	}
	push("")
	if answer.Moved || answer.Delivered != 0 {
		t.Fatalf("an unchanged push: %+v", answer)
	}

	write(t, dir, "server.js", `require("http").createServer((q,s)=>s.end("two")).listen(process.env.PORT)`)
	push("Say two")
	if !answer.Moved || answer.Delivered != http.StatusAccepted || answer.Head == before {
		t.Fatalf("a push: %+v", answer)
	}
	d := <-got
	mac := hmac.New(sha256.New, []byte(app.WebhookSecret))
	mac.Write(d.body)
	if d.event != "push" || d.sig != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("delivery event %q, signature %q", d.event, d.sig)
	}
	var ev struct {
		Ref, After string
		Repository struct {
			FullName string `json:"full_name"`
		}
		HeadCommit struct{ Message string } `json:"head_commit"`
	}
	json.Unmarshal(d.body, &ev)
	if ev.Ref != "refs/heads/main" || ev.After != answer.Head || ev.Repository.FullName != "acme/hello" || ev.HeadCommit.Message != "Say two" {
		t.Fatalf("delivery %s", d.body)
	}
	if head, err := g.HeadSHA(ctx, repo); err != nil || head != answer.Head {
		t.Fatalf("HeadSHA after the push = %q, %v; want %s", head, err, answer.Head)
	}
}

func TestGitRepoAtHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := helloDir(t, "one")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-qm", "First")
	write(t, dir, "untracked.txt", "not committed")

	f, ts := start(t, "pat", "acme/hello="+dir)
	repo, _ := f.gh.Repo("acme/hello")
	if repo.Head != git("rev-parse", "HEAD") || repo.Branch != "main" || len(repo.Files) != 2 || repo.History[""][0].Message != "First" {
		t.Fatalf("repo = head %s branch %s files %d history %+v", repo.Head, repo.Branch, len(repo.Files), repo.History)
	}

	write(t, dir, "server.js", "two")
	git("commit", "-qam", "Second")
	res, err := http.Post(ts.URL+"/_fake/push", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	repo, _ = f.gh.Repo("acme/hello")
	if repo.Head != git("rev-parse", "HEAD") || repo.Files["server.js"] != "two" || repo.History[""][0].Message != "Second" {
		t.Fatalf("after the push: head %s files %v", repo.Head, repo.Files)
	}
}

func TestStateKeepsTheApp(t *testing.T) {
	state := filepath.Join(t.TempDir(), "app.json")
	specs := []string{"acme/hello=" + helloDir(t, "one")}
	f, err := newFake(specs, "", state)
	if err != nil {
		t.Fatal(err)
	}
	m := manifest{Name: "meridian-x", RedirectURL: "http://m/github/callback"}
	m.HookAttributes.URL = "http://m/github/webhook"
	f.manifests["c1"] = m
	rec := httptest.NewRecorder()
	f.convert(rec, "c1")
	if rec.Code != http.StatusCreated {
		t.Fatalf("convert: %d %s", rec.Code, rec.Body)
	}
	again, err := newFake(specs, "", state)
	if err != nil {
		t.Fatal(err)
	}
	if again.app == nil || again.app.WebhookSecret != f.app.WebhookSecret || again.app.HookURL != m.HookAttributes.URL {
		t.Fatalf("after a restart the App is %+v", again.app)
	}
}
