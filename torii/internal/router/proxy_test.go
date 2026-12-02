package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/torii/internal/accesslog"
)

func backend(t *testing.T, name string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", name)
		w.Header().Set("X-Seen-Xff", r.Header.Get("X-Forwarded-For"))
		w.Header().Set("X-Seen-Proto", r.Header.Get("X-Forwarded-Proto"))
		w.Header().Set("X-Seen-Host", r.Header.Get("X-Forwarded-Host"))
		w.Header().Set("X-Seen-Orig-Host", r.Host)
		io.WriteString(w, "hello from "+name)
	}))
	t.Cleanup(s.Close)
	return s
}

func TestProxyRoutes(t *testing.T) {
	b1, b2 := backend(t, "one"), backend(t, "two")
	tb := NewTable()
	tb.Swap(Service{Name: "one", Target: strings.TrimPrefix(b1.URL, "http://"), Hosts: []string{"x.test"}})
	tb.Swap(Service{Name: "two", Target: strings.TrimPrefix(b2.URL, "http://"), Hosts: []string{"y.test"}})
	var logs bytes.Buffer
	h := NewProxy(tb, accesslog.New(&logs))

	req := httptest.NewRequest("GET", "http://x.test:8080/p?q=1", nil)
	req.RemoteAddr = "203.0.113.9:5555"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("X-Backend") != "one" {
		t.Fatalf("code=%d backend=%q", rec.Code, rec.Header().Get("X-Backend"))
	}
	if got := rec.Header().Get("X-Seen-Xff"); got != "203.0.113.9" {
		t.Errorf("xff = %q", got)
	}
	if got := rec.Header().Get("X-Seen-Proto"); got != "http" {
		t.Errorf("proto = %q", got)
	}
	if got := rec.Header().Get("X-Seen-Host"); got != "x.test:8080" {
		t.Errorf("fwd host = %q", got)
	}
	if got := rec.Header().Get("X-Seen-Orig-Host"); got != "x.test:8080" {
		t.Errorf("host = %q", got)
	}

	logs.Reset()
	req = httptest.NewRequest("GET", "http://nobody.test/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("unknown host code = %d", rec.Code)
	}
	if logs.Len() != 0 {
		t.Fatalf("unknown host logged: %s", logs.String())
	}
}

func TestProxyDialErrorIs502AndLogged(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(dead.URL, "http://")
	dead.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "dead", Target: addr, Hosts: []string{"d.test"}})
	var logs bytes.Buffer
	h := NewProxy(tb, accesslog.New(&logs))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "http://d.test/", nil))
	if rec.Code != 502 {
		t.Fatalf("code = %d", rec.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(logs.Bytes(), &m); err != nil {
		t.Fatalf("log: %v: %s", err, logs.String())
	}
	if m["status"] != float64(502) {
		t.Fatalf("logged status = %v", m["status"])
	}
}

func TestProxyHoldsTargetUntilBodyCopied(t *testing.T) {
	started := make(chan struct{})
	finish := make(chan struct{})
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(started)
		<-finish
		io.WriteString(w, "done")
	}))
	defer b.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "s", Target: strings.TrimPrefix(b.URL, "http://"), Hosts: []string{"s.test"}})
	_, tg, _ := tb.Lookup("s.test")
	front := httptest.NewServer(NewProxy(tb, accesslog.New(io.Discard)))
	defer front.Close()
	req, _ := http.NewRequest("GET", front.URL, nil)
	req.Host = "s.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started
	ctx, cancel := contextTimeout(30)
	defer cancel()
	if err := tg.Drain(ctx); err == nil {
		t.Fatal("drain finished while response body still streaming")
	}
	close(finish)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := contextTimeout(2000)
	defer cancel2()
	if err := tg.Drain(ctx2); err != nil {
		t.Fatalf("drain after completion: %v", err)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestProxyLogsAbortedStreamedResponse(t *testing.T) {
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 32<<10)
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(time.Millisecond)
		}
	}))
	defer b.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "s", Target: strings.TrimPrefix(b.URL, "http://"), Hosts: []string{"s.test"}})
	var logs syncBuf
	front := httptest.NewServer(NewProxy(tb, accesslog.New(&logs)))
	defer front.Close()

	req, _ := http.NewRequest("GET", front.URL, nil)
	req.Host = "s.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1024)
	if _, err := io.ReadFull(resp.Body, buf); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	http.DefaultClient.CloseIdleConnections()

	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(logs.String(), "\n") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if n := strings.Count(logs.String(), "\n"); n != 1 {
		t.Fatalf("log lines = %d: %s", n, logs.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(logs.String()), &m); err != nil || m["msg"] != "Request" {
		t.Fatalf("bad line: %v %s", err, logs.String())
	}
}

func TestProxyClientGoneIs499(t *testing.T) {
	hung := make(chan struct{})
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(hung)
		<-r.Context().Done()
	}))
	defer b.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "s", Target: strings.TrimPrefix(b.URL, "http://"), Hosts: []string{"s.test"}})
	var logs syncBuf
	h := NewProxy(tb, accesslog.New(&logs))

	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-hung; cancel() }()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "http://s.test/", nil).WithContext(ctx))

	logs.mu.Lock()
	defer logs.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(logs.b.Bytes(), &m); err != nil {
		t.Fatalf("log: %v: %s", err, logs.b.String())
	}
	if m["status"] != float64(499) {
		t.Fatalf("logged status = %v, want 499", m["status"])
	}
}
