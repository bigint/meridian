package sync

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/server/internal/githost/githubtest"
)

const branchPath = "/repos/example/infra/branches/main"

// logged is what the syncer logs, from now on.
func (w *world) logged() *bytes.Buffer {
	var buf bytes.Buffer
	w.syncer.Log = slog.New(slog.NewTextHandler(&buf, nil))
	return &buf
}

func warnings(buf *bytes.Buffer) int { return strings.Count(buf.String(), "level=WARN") }

func TestSyncNowKeepsGitHubsErrorOnTheProject(t *testing.T) {
	w := newWorld(t)
	buf := w.logged()
	w.syncNow()
	p := w.project()
	if !p.CheckedAt.Valid || !p.CheckedAt.Time.Time.Equal(w.clock.Now()) || p.SyncError.Valid {
		t.Fatalf("checked_at %+v, sync_error %+v; want now and none", p.CheckedAt, p.SyncError)
	}
	checked, updated := p.CheckedAt, p.UpdatedAt

	w.clock.Advance(30 * time.Second)
	w.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusBadGateway, Body: `{"message":"Bad gateway"}`})
	w.syncNow()
	p = w.project()
	if !strings.Contains(p.SyncError.String, "502") {
		t.Errorf("sync_error = %q, want it to say 502", p.SyncError.String)
	}
	if !p.CheckedAt.Time.Time.Equal(checked.Time.Time) {
		t.Errorf("checked_at moved to %+v from %+v", p.CheckedAt, checked)
	}
	if n := warnings(buf); n != 1 {
		t.Errorf("%d warn lines, want 1:\n%s", n, buf)
	}
	if line := buf.String(); !strings.Contains(line, repoName) || !strings.Contains(line, "502") {
		t.Errorf("the line should name the repository and the message:\n%s", line)
	}
	w.syncNow()
	if n := warnings(buf); n != 1 {
		t.Errorf("%d warn lines after the same error again, want 1", n)
	}

	w.clock.Advance(30 * time.Second)
	w.fake.Clear()
	w.syncNow()
	p = w.project()
	if p.SyncError.Valid || !p.CheckedAt.Time.Time.Equal(w.clock.Now()) {
		t.Errorf("sync_error %+v, checked_at %+v; want none and now", p.SyncError, p.CheckedAt)
	}
	if !p.UpdatedAt.Time.Equal(updated.Time) {
		t.Errorf("updated_at moved from %v to %v: checked_at and sync_error are column writes", updated, p.UpdatedAt)
	}
}

func TestSyncNowWhileRateLimitedAsksNothing(t *testing.T) {
	w := newWorld(t)
	reset := w.clock.Now().Add(10 * time.Minute)
	w.fake.Fail("GET", branchPath, githubtest.Response{
		Status: http.StatusForbidden, Body: `{"message":"API rate limit exceeded"}`, Times: 1,
		Header: map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)},
	})
	w.syncNow()
	w.syncNow()
	if n := w.fake.Count("GET", branchPath); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if got := w.project().SyncError.String; !strings.HasPrefix(got, "GitHub's API rate limit is used up") {
		t.Errorf("sync_error = %q", got)
	}
}

func TestSyncErrorIsCutAtFiveHundredCharacters(t *testing.T) {
	w := newWorld(t)
	w.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusBadGateway, Body: `{"message":"` + strings.Repeat("x", 600) + `"}`})
	w.syncNow()
	got := w.project().SyncError.String
	if len(got) != 500 || !strings.HasSuffix(got, "...") {
		t.Errorf("sync_error is %d bytes ending %q, want 500 ending ...", len(got), got[max(0, len(got)-5):])
	}
}

func TestKeptMessage(t *testing.T) {
	long := strings.Repeat("é", 400) // 800 bytes
	for _, c := range []struct{ name, in string }{
		{"a query string", "GET https://api.example.com/repos/a/b/commits?access_token=secret&page=2: 500 - boom"},
		{"a fragment", "see https://example.com/x#token=secret ok"},
		{"invalid UTF-8", "bad \xff\xfe bytes"},
		{"many characters", long},
	} {
		got := keptMessage(c.in)
		if !utf8.ValidString(got) || len(got) > 500 || strings.Contains(got, "secret") || strings.Contains(got, "?") && strings.Contains(c.in, "?access") {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	for in, want := range map[string]string{
		"GET https://api.example.com/a?x=1: 500":                  "GET https://api.example.com/a: 500",
		"GET HTTPS://api.example.com/a?x=1: 500":                  "GET HTTPS://api.example.com/a: 500",
		"see https://user:secret@example.com/x ok":                "see https://example.com/x ok",
		"see Http://token@example.com ok":                         "see Http://example.com ok",
		"at https://x-access-token:s@cret@example.com/a.git?b#c.": "at https://example.com/a.git.",
		"mail me@example.com about https://example.com/a@b":       "mail me@example.com about https://example.com/a@b",
	} {
		if got := keptMessage(in); got != want {
			t.Errorf("keptMessage(%q) = %q, want %q", in, got, want)
		}
	}
	if got := keptMessage(strings.Repeat("a", 500)); len(got) != 500 || strings.HasSuffix(got, "...") {
		t.Errorf("a message of exactly 500 is cut: %d bytes", len(got))
	}
	if got := keptMessage(long); !strings.HasSuffix(got, "...") || len(got) > 500 {
		t.Errorf("long = %d bytes", len(got))
	}
}

func TestSyncKeepsEverythingWhenGitHubFailsMidway(t *testing.T) {
	w := newWorld(t)
	w.syncNow()
	before := w.apps()
	if w.project().LastSyncedSha.String != headA {
		t.Fatal("not synced")
	}

	api := strings.Replace(w.fixture["deploy/api.yml"], "image: example/api", "image: example/api2", 1)
	w.setRepo(map[string]*string{"deploy/api.yml": &api}, sha("b"), nil)
	w.fake.Fail("GET", "/repos/example/infra/commits", githubtest.Response{Status: http.StatusInternalServerError, Body: `{"message":"Server Error"}`})
	w.clock.Advance(30 * time.Second)
	w.syncNow()

	after := w.apps()
	if len(after) != len(before) {
		t.Fatalf("%d apps, want %d", len(after), len(before))
	}
	for i := range before {
		if !maps.Equal(after[i].SourceShas, before[i].SourceShas) || after[i].Image != before[i].Image {
			t.Errorf("%s changed: %+v", after[i].Service, after[i])
		}
	}
	p := w.project()
	if p.LastSyncedSha.String != headA || !strings.Contains(p.SyncError.String, "500") {
		t.Errorf("last_synced_sha %q, sync_error %q; want a, and 500", p.LastSyncedSha.String, p.SyncError.String)
	}

	w.fake.Clear()
	reset := w.clock.Now().Add(time.Hour)
	w.fake.Fail("GET", "/repos/example/infra/commits", githubtest.Response{
		Status: http.StatusForbidden, Body: `{"message":"API rate limit exceeded"}`, Times: 1,
		Header: map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)},
	})
	w.clock.Advance(30 * time.Second)
	w.syncNow()
	if got := w.project().SyncError.String; !strings.HasPrefix(got, "GitHub's API rate limit is used up") {
		t.Errorf("sync_error = %q, want the rate limit's", got)
	}
	sent := len(w.fake.Requests())
	w.clock.Advance(30 * time.Second)
	w.syncNow()
	if n := len(w.fake.Requests()); n != sent {
		t.Errorf("%d requests while held, want none", n-sent)
	}

	w.clock.Advance(time.Hour)
	w.syncNow()
	p = w.project()
	if p.LastSyncedSha.String != sha("b") || p.SyncError.Valid {
		t.Errorf("last_synced_sha %q, sync_error %+v; want b, none", p.LastSyncedSha.String, p.SyncError)
	}
}

func TestSyncOfAMissingRepositoryKeepsItsApps(t *testing.T) {
	w := newWorld(t)
	w.syncNow()
	releases := w.count(`SELECT count(*) FROM releases`)
	w.fake.RemoveRepo(repoName)
	w.clock.Advance(30 * time.Second)
	w.syncNow()
	if n := len(w.apps()); n != 4 {
		t.Errorf("%d apps, want 4", n)
	}
	if n := w.count(`SELECT count(*) FROM releases`); n != releases {
		t.Errorf("%d releases, want %d", n, releases)
	}
	if got := w.project().SyncError.String; !strings.Contains(got, "404") {
		t.Errorf("sync_error = %q, want it to say 404", got)
	}
}

func TestAProjectIsUnsyncedUntilSyncNowReadsIt(t *testing.T) {
	w := newWorld(t)
	unsynced := func() bool {
		p := w.project()
		return Unsynced(p.CheckedAt, p.CreatedAt, w.clock.Now())
	}
	if unsynced() {
		t.Error("a project created now is unsynced")
	}
	w.clock.Advance(2*time.Minute + time.Second)
	if !unsynced() {
		t.Error("a project never read for 2 minutes is not unsynced")
	}
	w.syncNow()
	if unsynced() {
		t.Error("a project read now is unsynced")
	}
	w.clock.Advance(2*time.Minute + time.Second)
	if !unsynced() {
		t.Error("a project not read again for 2 minutes is not unsynced")
	}
}

func TestASyncThatFailsOtherwiseSaysSoOnTheProject(t *testing.T) {
	const kept = "Meridian couldn't finish syncing; see the server log."

	t.Run("a failed write", func(t *testing.T) {
		w := newWorld(t)
		boom := errors.New("boom")
		w.syncer.failBeforeCommit = func() error { return boom }
		if err := w.syncer.SyncNow(w.ctx, w.projectID, false); !errors.Is(err, boom) {
			t.Fatalf("SyncNow = %v, want boom", err)
		}
		if got := w.project().SyncError.String; got != kept {
			t.Errorf("sync_error = %q, want %q", got, kept)
		}

		w.syncer.failBeforeCommit = nil
		w.syncNow()
		if p := w.project(); p.SyncError.Valid {
			t.Errorf("sync_error = %q after a sync that finished", p.SyncError.String)
		}
	})

	t.Run("the hold running out", func(t *testing.T) {
		w := newWorld(t)
		ctx, cancel := context.WithDeadline(w.ctx, time.Now().Add(-time.Second))
		defer cancel()
		if err := w.syncer.SyncNow(ctx, w.projectID, false); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("SyncNow = %v, want the deadline's error", err)
		}
		if got := w.project().SyncError.String; got != kept {
			t.Errorf("sync_error = %q, want %q", got, kept)
		}
	})
}

func TestSyncNowReturnsOtherErrors(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE projects SET sync_error = 'earlier' WHERE id = ?`, w.projectID)
	ctx, cancel := context.WithCancel(w.ctx)
	cancel()
	err := w.syncer.SyncNow(ctx, w.projectID, false)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("SyncNow = %v, want the context's error", err)
	}
	if got := w.project().SyncError.String; got != "earlier" {
		t.Errorf("sync_error = %q, want it left alone", got)
	}
	if w.project().CheckedAt.Valid {
		t.Error("checked_at was written")
	}
}

func TestSyncNowPollsBuildsAfterASync(t *testing.T) {
	w := newWorld(t)
	var polled []int64
	w.syncer.PollBuilds = func(_ context.Context, projectID int64) error {
		polled = append(polled, projectID)
		return nil
	}
	w.syncNow()
	if len(polled) != 1 || polled[0] != w.projectID {
		t.Fatalf("polled %v, want project %d once", polled, w.projectID)
	}

	// No poll when the sync itself fails.
	w.fake.Fail("GET", branchPath, githubtest.Response{Status: http.StatusBadGateway, Body: `{"message":"Bad gateway"}`})
	w.syncNow()
	if len(polled) != 1 {
		t.Fatalf("polled %v after a failed sync, want no new poll", polled)
	}

	// Its error is SyncNow's.
	w.fake.Clear()
	w.syncer.PollBuilds = func(context.Context, int64) error { return errors.New("the store is gone") }
	if err := w.syncer.SyncNow(w.ctx, w.projectID, false); err == nil || !strings.Contains(err.Error(), "the store is gone") {
		t.Fatalf("SyncNow = %v, want the poll's error", err)
	}
}
