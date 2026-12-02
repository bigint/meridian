package router

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/torii/internal/accesslog"
)

func addr(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }

func healthy(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	t.Cleanup(s.Close)
	return s
}

var fast = DeployOptions{HealthPath: "/up", HealthTimeout: 300 * time.Millisecond, DrainTimeout: 3 * time.Second, Interval: 10 * time.Millisecond}

func TestDeployHealthFailureKeepsOld(t *testing.T) {
	a := healthy(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(a), Hosts: []string{"x.test"}})
	err := tb.Deploy(context.Background(), Service{Name: "app", Target: addr(bad), Hosts: []string{"x.test"}}, fast, http.DefaultClient)
	if err == nil {
		t.Fatal("want error")
	}
	_, tgt, ok := tb.Lookup("x.test")
	if !ok || tgt.Addr != addr(a) {
		t.Fatalf("target = %v", tgt)
	}
}

func TestDeployNewService(t *testing.T) {
	b := healthy(t)
	tb := NewTable()
	if err := tb.Deploy(context.Background(), Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, fast, http.DefaultClient); err != nil {
		t.Fatal(err)
	}
	if _, tgt, ok := tb.Lookup("x.test"); !ok || tgt.Addr != addr(b) {
		t.Fatal("not routed")
	}
}

func TestDeployCancelKeepsOld(t *testing.T) {
	a := healthy(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(a), Hosts: []string{"x.test"}})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	o := fast
	o.HealthTimeout = 10 * time.Second
	err := tb.Deploy(ctx, Service{Name: "app", Target: addr(bad), Hosts: []string{"x.test"}}, o, http.DefaultClient)
	if err != context.DeadlineExceeded {
		t.Fatalf("err = %v", err)
	}
	if _, tgt, _ := tb.Lookup("x.test"); tgt.Addr != addr(a) {
		t.Fatal("old not serving")
	}
}

func TestDeployDrainsInFlight(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		io.WriteString(w, "slow")
	}))
	defer slow.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "b") }))
	defer b.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(slow), Hosts: []string{"x.test"}})
	h := NewProxy(tb, accesslog.New(io.Discard))
	front := httptest.NewServer(h)
	defer front.Close()

	get := func() (int, string) {
		req, _ := http.NewRequest("GET", front.URL+"/", nil)
		req.Host = "x.test"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	type res struct {
		code int
		body string
	}
	inflight := make(chan res, 1)
	go func() { c, b := get(); inflight <- res{c, b} }()
	time.Sleep(100 * time.Millisecond)

	deployed := make(chan error, 1)
	go func() {
		deployed <- tb.Deploy(context.Background(), Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, fast, http.DefaultClient)
	}()
	time.Sleep(150 * time.Millisecond)
	if c, body := get(); c != 200 || body != "b" {
		t.Fatalf("during drain: %d %q", c, body)
	}
	select {
	case <-deployed:
		t.Fatal("Deploy returned before in-flight request finished")
	default:
	}
	if err := <-deployed; err != nil {
		t.Fatal(err)
	}
	if r := <-inflight; r.code != 200 || r.body != "slow" {
		t.Fatalf("in-flight: %+v", r)
	}
}

func TestDeployDrainTimeoutReturnsNil(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer slow.Close()
	b := healthy(t)
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(slow), Hosts: []string{"x.test"}})
	front := httptest.NewServer(NewProxy(tb, accesslog.New(io.Discard)))
	defer front.Close()
	go func() {
		req, _ := http.NewRequest("GET", front.URL+"/", nil)
		req.Host = "x.test"
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	time.Sleep(100 * time.Millisecond)
	o := fast
	o.DrainTimeout = 50 * time.Millisecond
	start := time.Now()
	if err := tb.Deploy(context.Background(), Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, o, http.DefaultClient); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Fatalf("took %v", d)
	}
}
