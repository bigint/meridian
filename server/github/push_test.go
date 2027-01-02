package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

const secret = "webhook secret"

// fakeGitHub has one branch. onHead runs before each answer, as if GitHub were slow.
type fakeGitHub struct {
	*githost.GitHub
	head   string
	err    error
	onHead func()
}

func (f *fakeGitHub) Head(context.Context, string, string) (githost.Commit, error) {
	if f.err != nil {
		return githost.Commit{}, f.err
	}
	head := f.head
	if f.onHead != nil {
		f.onHead()
	}
	return githost.Commit{SHA: head, Message: "commit " + head}, nil
}

func (f *fakeGitHub) ChangedFiles(context.Context, string, string, string) ([]string, error) {
	return []string{"main.go"}, nil
}

func newTestHandler(t *testing.T, git *fakeGitHub) (*Handler, uuid.UUID) {
	t.Helper()
	st := storetest.Open(t)
	worlds, err := world.Load(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	v := vault.New([32]byte{1})
	git.GitHub = githost.New()
	settings := service.DefaultSettings(service.SourceKindRepo)
	repo, branch := "acme/shop", "main"
	settings.Source.Repo, settings.Source.Branch = &repo, &branch
	id := storetest.Service(t, st, "shop", settings)
	setHead(t, st, id, "a")
	tx, err := st.Write(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if err := vault.PutSecret(context.Background(), tx, v, vault.SecretGitHubWebhook, secret, store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	return New(st, hub.New(st, &config.Config{}, make(chan struct{}, 1)), v, git, worlds), id
}

func setHead(t *testing.T, st *store.Store, id uuid.UUID, sha string) {
	t.Helper()
	storetest.Exec(t, st, "UPDATE services SET last_head = $1 WHERE id = $2", sha, id)
}

func queued(t *testing.T, s *Handler, id uuid.UUID) string {
	t.Helper()
	return storetest.One[string](t, s.Store,
		`SELECT COALESCE((SELECT commit_sha FROM deployments
           WHERE service_id = $1 AND status = 'queued'), '')`, id)
}

func kept(t *testing.T, s *Handler) int {
	t.Helper()
	return storetest.One[int](t, s.Store, "SELECT count(*) FROM pushes")
}

func send(s *Handler, body string) int {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	r := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	if err := s.handleReceive(w, r); err != nil {
		return http.StatusInternalServerError
	}
	return w.Code
}

const pushBC = `{"ref":"refs/heads/main","before":"b","after":"c","repository":{"full_name":"acme/shop"},"head_commit":{"message":"third"}}`

// Two pushes at once: while the second asks GitHub for the head, the first records its own.
func TestPushSurvivesAnotherHead(t *testing.T) {
	git := &fakeGitHub{head: "c"}
	s, id := newTestHandler(t, git)
	git.onHead = func() {
		git.onHead = nil
		setHead(t, s.Store, id, "b")
	}
	if err := s.onPush(context.Background(), push{Repo: "acme/shop", Branch: "main", Before: "b", After: "c"}); err != nil {
		t.Fatal(err)
	}
	if got := queued(t, s, id); got != "c" {
		t.Fatalf("queued %q, not c", got)
	}
}

func TestPushSurvivesGitHubDown(t *testing.T) {
	git := &fakeGitHub{head: "c", err: errors.New("GitHub answered 502")}
	s, id := newTestHandler(t, git)
	ctx := context.Background()
	if code := send(s, pushBC); code != http.StatusAccepted {
		t.Fatalf("the webhook answered %d", code)
	}
	if err := s.answerPushes(ctx); err != nil {
		t.Fatal(err)
	}
	if queued(t, s, id) != "" || kept(t, s) != 1 {
		t.Fatal("the push isn't kept while GitHub is down")
	}
	git.err = nil
	if err := s.answerPushes(ctx); err != nil {
		t.Fatal(err)
	}
	if queued(t, s, id) != "" {
		t.Fatal("tried again without waiting")
	}
	storetest.Exec(t, s.Store, "UPDATE pushes SET next_try_at = now()")
	if err := s.answerPushes(ctx); err != nil {
		t.Fatal(err)
	}
	if got := queued(t, s, id); got != "c" || kept(t, s) != 0 {
		t.Fatalf("queued %q, %d kept", got, kept(t, s))
	}
}

// A push that can't be kept is refused, so GitHub is asked for it again.
func TestPushRefusedWhenNotKept(t *testing.T) {
	s, _ := newTestHandler(t, &fakeGitHub{})
	storetest.Exec(t, s.Store, "DROP TABLE pushes")
	if code := send(s, pushBC); code != http.StatusInternalServerError {
		t.Fatalf("the webhook answered %d", code)
	}
}

// One whose repository is gone, or that failed for a day, isn't tried forever.
func TestPushGivesUp(t *testing.T) {
	git := &fakeGitHub{err: githost.ErrNoBranch}
	s, _ := newTestHandler(t, git)
	ctx := context.Background()
	send(s, pushBC)
	if err := s.answerPushes(ctx); err != nil || kept(t, s) != 0 {
		t.Fatalf("a branch that is gone: %v, %d kept", err, kept(t, s))
	}
	git.err = errors.New("GitHub answered 502")
	send(s, pushBC)
	storetest.Exec(t, s.Store, "UPDATE pushes SET received_at = now() - $1::interval", dropAfter+time.Minute)
	if err := s.answerPushes(ctx); err != nil || kept(t, s) != 0 {
		t.Fatalf("a day old: %v, %d kept", err, kept(t, s))
	}
}
