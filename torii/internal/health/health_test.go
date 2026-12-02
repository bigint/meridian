package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitPassesAfterFailures(t *testing.T) {
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= 2 {
			w.WriteHeader(503)
		}
	}))
	defer s.Close()
	if err := Wait(context.Background(), s.Client(), s.URL, 10*time.Millisecond, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Fatalf("attempts = %d", n.Load())
	}
}

func TestWaitTimesOut(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer s.Close()
	start := time.Now()
	err := Wait(context.Background(), s.Client(), s.URL, 10*time.Millisecond, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d < 150*time.Millisecond || d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestWaitRedirectPasses(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer s.Close()
	if err := Wait(context.Background(), s.Client(), s.URL, 10*time.Millisecond, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestWaitHangingBackend(t *testing.T) {
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer s.Close()
	defer close(release)
	start := time.Now()
	err := Wait(context.Background(), s.Client(), s.URL, 10*time.Millisecond, 300*time.Millisecond)
	if err == nil {
		t.Fatal("want error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestWaitContextCancel(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := Wait(ctx, s.Client(), s.URL, 10*time.Millisecond, 10*time.Second)
	if err != context.DeadlineExceeded {
		t.Fatalf("err = %v", err)
	}
}
