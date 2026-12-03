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

// deploy promotes s and then drains the old target, as the control server
// does.
func deploy(ctx context.Context, tb *Table, s Service, o DeployOptions) error {
	drain, err := tb.Promote(ctx, s, o, http.DefaultClient)
	if err != nil {
		return err
	}
	drain()
	return nil
}

var fast = DeployOptions{HealthPath: "/up", HealthTimeout: 300 * time.Millisecond, DrainTimeout: 3 * time.Second, Interval: 10 * time.Millisecond}

func TestPromoteHealthFailureKeepsOld(t *testing.T) {
	a := healthy(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(a), Hosts: []string{"x.test"}})
	err := deploy(context.Background(), tb, Service{Name: "app", Target: addr(bad), Hosts: []string{"x.test"}}, fast)
	if err == nil {
		t.Fatal("want error")
	}
	_, tgt, ok := tb.Lookup("x.test")
	if !ok || tgt.Addr != addr(a) {
		t.Fatalf("target = %v", tgt)
	}
}

func TestPromoteNewService(t *testing.T) {
	b := healthy(t)
	tb := NewTable()
	if err := deploy(context.Background(), tb, Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, fast); err != nil {
		t.Fatal(err)
	}
	if _, tgt, ok := tb.Lookup("x.test"); !ok || tgt.Addr != addr(b) {
		t.Fatal("not routed")
	}
}

func TestPromoteCancelKeepsOld(t *testing.T) {
	a := healthy(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	tb := NewTable()
	tb.Swap(Service{Name: "app", Target: addr(a), Hosts: []string{"x.test"}})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	o := fast
	o.HealthTimeout = 10 * time.Second
	err := deploy(ctx, tb, Service{Name: "app", Target: addr(bad), Hosts: []string{"x.test"}}, o)
	if err != context.DeadlineExceeded {
		t.Fatalf("err = %v", err)
	}
	if _, tgt, _ := tb.Lookup("x.test"); tgt.Addr != addr(a) {
		t.Fatal("old not serving")
	}
}

func TestPromoteDrainsInFlight(t *testing.T) {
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
		deployed <- deploy(context.Background(), tb, Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, fast)
	}()
	time.Sleep(150 * time.Millisecond)
	if c, body := get(); c != 200 || body != "b" {
		t.Fatalf("during drain: %d %q", c, body)
	}
	select {
	case <-deployed:
		t.Fatal("drain returned before the in-flight request finished")
	default:
	}
	if err := <-deployed; err != nil {
		t.Fatal(err)
	}
	if r := <-inflight; r.code != 200 || r.body != "slow" {
		t.Fatalf("in-flight: %+v", r)
	}
}

func TestPromoteDrainTimeoutReturns(t *testing.T) {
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
	if err := deploy(context.Background(), tb, Service{Name: "app", Target: addr(b), Hosts: []string{"x.test"}}, o); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Fatalf("took %v", d)
	}
}
