package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// testAPI is the client of a Meridian that answers with handler, and a build's id.
func testAPI(t *testing.T, handler http.HandlerFunc) (*API, uuid.UUID) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	at, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &API{Meridian: proto.NewMeridian(proto.Config{URL: at, Token: "token"}, "test", 0)}, uuid.New()
}

// logServer is a Meridian that answers each log post with the next of statuses, then 200, and
// keeps the text it took.
type logServer struct {
	mu       sync.Mutex
	statuses []int
	posts    int
	text     string
}

func (s *logServer) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posts++
	if len(s.statuses) > 0 {
		status := s.statuses[0]
		s.statuses = s.statuses[1:]
		w.WriteHeader(status)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.text += string(body)
}

// ship sends one line and ends the log: how many posts it took, and the text that arrived.
func ship(t *testing.T, shutdown context.Context, statuses ...int) (int, string) {
	t.Helper()
	meridian := &logServer{statuses: statuses}
	api, id := testAPI(t, meridian.handle)
	log, shipped := startLog(shutdown, api, id, func() {})
	log.Line("Build failed: exit status 1")
	log.Close()
	select {
	case <-shipped:
	case <-time.After(30 * time.Second):
		t.Fatal("the log never ended")
	}
	meridian.mu.Lock()
	defer meridian.mu.Unlock()
	return meridian.posts, meridian.text
}

func TestLastLinesOutliveARestart(t *testing.T) {
	if _, text := ship(t, context.Background(), http.StatusBadGateway, http.StatusServiceUnavailable); text != "Build failed: exit status 1\n" {
		t.Errorf("got %q, want the last line", text)
	}
}

func TestLastLinesGivenUp(t *testing.T) {
	stopping, stop := context.WithCancel(context.Background())
	stop()
	for name, sent := range map[string]struct {
		shutdown context.Context
		status   int
	}{
		"refused":           {context.Background(), http.StatusRequestEntityTooLarge},
		"stopped":           {context.Background(), http.StatusConflict},
		"builder is ending": {stopping, http.StatusBadGateway},
	} {
		if posts, text := ship(t, sent.shutdown, sent.status); posts != 1 || text != "" {
			t.Errorf("%s: got %d posts and %q, want one post", name, posts, text)
		}
	}
}
