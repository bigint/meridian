package githost

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/githost/githubtest"
)

// refused is an answer GitHub gives when it wants Meridian to stop.
func refused(status int, message string, header map[string]string) githubtest.Response {
	return githubtest.Response{Status: status, Header: header, Body: `{"message":"` + message + `"}`, Times: 1}
}

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// rateLimited is err as an *Error of kind ErrRateLimited.
func rateLimited(t *testing.T, err error) *Error {
	t.Helper()
	e := asError(t, err)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("error %q is not ErrRateLimited", e.Message)
	}
	return e
}

func assertTime(t *testing.T, name string, got, want time.Time) {
	t.Helper()
	if d := got.Sub(want); d < -time.Second || d > time.Second {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestHourLimitHoldsUntilReset(t *testing.T) {
	e := tokenEnv(t)
	reset := e.clock.Now().Add(10 * time.Minute)
	e.fake.Fail("GET", branchPath, refused(http.StatusForbidden, "API rate limit exceeded for installation ID 1.",
		map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": unix(reset)}))

	_, err := e.gh.HeadSHA(context.Background(), infra)
	limited := rateLimited(t, err)
	assertTime(t, "RetryAt", limited.RetryAt, reset)
	want := "GitHub's API rate limit is used up until " + reset.UTC().Format("15:04") + " UTC. Meridian asks again after that."
	if limited.Message != want {
		t.Fatalf("message %q, want %q", limited.Message, want)
	}

	_, err = e.gh.HeadSHA(context.Background(), infra)
	rateLimited(t, err)
	if n := e.fake.Count("GET", branchPath); n != 1 {
		t.Fatalf("%d branch requests while held, want 1", n)
	}

	e.clock.Advance(10*time.Minute + time.Second)
	if sha, err := e.gh.HeadSHA(context.Background(), infra); err != nil || sha != strings.Repeat("a", 40) {
		t.Fatalf("after the reset: %q, %v", sha, err)
	}
}

func TestSecondaryLimitWaitsRetryAfterOrAMinute(t *testing.T) {
	e := tokenEnv(t)
	e.fake.Fail("GET", branchPath, refused(http.StatusTooManyRequests, "You have exceeded a secondary rate limit.",
		map[string]string{"Retry-After": "120"}))
	_, err := e.gh.HeadSHA(context.Background(), infra)
	assertTime(t, "RetryAt", rateLimited(t, err).RetryAt, e.clock.Now().Add(2*time.Minute))

	e.clock.Advance(2*time.Minute + time.Second)
	// Every answer carries the hourly limit's reset, which isn't the secondary limit's.
	e.fake.Fail("GET", branchPath, refused(http.StatusForbidden, "You have exceeded a secondary rate limit.",
		map[string]string{"X-RateLimit-Remaining": "4000", "X-RateLimit-Reset": unix(e.clock.Now().Add(50 * time.Minute))}))
	_, err = e.gh.HeadSHA(context.Background(), infra)
	assertTime(t, "RetryAt", rateLimited(t, err).RetryAt, e.clock.Now().Add(time.Minute))
	if n := e.fake.Count("GET", branchPath); n != 2 {
		t.Fatalf("%d branch requests, want 2", n)
	}
}

func TestLastRequestOfTheHourWorksThenHolds(t *testing.T) {
	e := tokenEnv(t)
	reset := e.clock.Now().Add(5 * time.Minute)
	e.fake.Fail("GET", branchPath, githubtest.Response{
		Status: http.StatusOK, Body: `{"name":"main","commit":{"sha":"` + strings.Repeat("c", 40) + `"}}`, Times: 1,
		Header: map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": unix(reset)},
	})
	if sha, err := e.gh.HeadSHA(context.Background(), infra); err != nil || sha != strings.Repeat("c", 40) {
		t.Fatalf("HeadSHA = %q, %v", sha, err)
	}
	_, err := e.gh.HeadSHA(context.Background(), infra)
	assertTime(t, "RetryAt", rateLimited(t, err).RetryAt, reset)
	if n := e.fake.Count("GET", branchPath); n != 1 {
		t.Fatalf("%d branch requests, want 1", n)
	}
}

func TestHoldIsPerInstallation(t *testing.T) {
	e := appEnv(t)
	e.fake.SetRepo("example/homelab", githubtest.Repo{})
	e.fake.SetRepo("example/lab", githubtest.Repo{})
	e.fake.Fail("GET", branchPath, refused(http.StatusForbidden, "API rate limit exceeded for installation ID 1.",
		map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": unix(e.clock.Now().Add(10 * time.Minute))}))
	ctx := context.Background()

	_, err := e.gh.HeadSHA(ctx, infra)
	rateLimited(t, err)

	_, err = e.gh.HeadSHA(ctx, Repo{FullName: "example/homelab", Branch: "main", InstallationID: 1})
	rateLimited(t, err)
	if n := e.fake.Count("", "/repos/example/homelab"); n != 0 {
		t.Fatalf("%d requests for a repository on the held installation", n)
	}

	if sha, err := e.gh.HeadSHA(ctx, Repo{FullName: "example/lab", Branch: "main", InstallationID: 2}); err != nil || sha != strings.Repeat("a", 40) {
		t.Fatalf("installation 2: %q, %v", sha, err)
	}
}

func TestHoldIsClamped(t *testing.T) {
	e := tokenEnv(t)
	e.fake.Fail("GET", branchPath, refused(http.StatusTooManyRequests, "You have exceeded a secondary rate limit.",
		map[string]string{"Retry-After": "5"}))
	_, err := e.gh.HeadSHA(context.Background(), infra)
	assertTime(t, "RetryAt", rateLimited(t, err).RetryAt, e.clock.Now().Add(time.Minute))

	e.clock.Advance(time.Minute + time.Second)
	e.fake.Fail("GET", branchPath, refused(http.StatusForbidden, "API rate limit exceeded for user ID 1.",
		map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": unix(e.clock.Now().Add(3 * time.Hour))}))
	_, err = e.gh.HeadSHA(context.Background(), infra)
	assertTime(t, "RetryAt", rateLimited(t, err).RetryAt, e.clock.Now().Add(time.Hour))
}
