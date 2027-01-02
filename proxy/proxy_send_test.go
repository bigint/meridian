package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/bigint/meridian/proto"
)

// anyone admits every peer.
type anyone struct{}

func (anyone) Admits(netip.Addr) bool { return true }

// servingProxy is the tunnel listener's proxy, routing app.example.com to backend.
func servingProxy(backend *httptest.Server) *Proxy {
	table := newTable()
	table.Swap(proto.Service{Name: "app", Target: addrOf(backend), Hosts: []string{"app.example.com"}})
	proxy := newProxy(table, newHop(nil, "edge-1"), newTransport(), newAccessLog(newStdout()), anyone{})
	proxy.Remote = newRemote()
	return proxy
}

func visit(proxy *Proxy, method, url, from string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, url, nil)
	request.RemoteAddr = from
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	return recorder
}

// echoHeaders answers the headers the backend got.
func echoHeaders() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range []string{xForwardedFor, xForwardedProto, xRealIP, cfConnectingIP} {
			w.Header().Set("Got-"+name, r.Header.Get(name))
		}
		_, _ = io.WriteString(w, "app")
	}))
}

func addrOf(server *httptest.Server) string {
	return strings.TrimPrefix(server.URL, "http://")
}

// closedAddr is an address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// edgeTo is an edge with no copy of its own, routing app.example.com to these nodes' proxies.
func edgeTo(addrs ...string) *Proxy {
	proxy := newProxy(newTable(), newHop(nil, "edge-1"), newTransport(), newAccessLog(newStdout()), anyone{})
	proxy.Remote = newRemote()
	proxy.Remote.Set(proto.Routes{"app.example.com": addrs})
	return proxy
}

// peerNode is another node's peer listener; target "" runs nothing.
func peerNode(target string) *httptest.Server {
	table := newTable()
	if target != "" {
		table.Swap(proto.Service{Name: "app", Target: target, Hosts: []string{"app.example.com"}})
	}
	return httptest.NewServer(newProxy(table, newHop(nil, "node"), newTransport(), newAccessLog(newStdout()), anyone{}))
}

func post(proxy *Proxy, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "https://app.example.com/", strings.NewReader(body))
	request.RemoteAddr = "203.0.113.5:4000"
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	return recorder
}

// What the connector says of the visitor reaches the app.
func TestTunnelVisitorReachesTheApp(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	got := visit(servingProxy(backend), http.MethodGet, "http://app.example.com/", "10.0.4.9:4000", map[string]string{
		xForwardedFor:   "192.0.2.7",
		xForwardedProto: "https",
		cfConnectingIP:  "192.0.2.7",
	})
	if got.Code != http.StatusOK {
		t.Fatalf("got %d", got.Code)
	}
	for name, want := range map[string]string{
		xRealIP:         "192.0.2.7",
		xForwardedProto: "https",
		xForwardedFor:   "192.0.2.7, 10.0.4.9",
	} {
		if v := got.Header().Get("Got-" + name); v != want {
			t.Errorf("%s: got %q, want %q", name, v, want)
		}
	}
}

func TestEveryRemainingAddressIsTried(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(w, r.Body)
	}))
	defer backend.Close()
	proxy := edgeTo(closedAddr(t), closedAddr(t), addrOf(backend))
	for n := range 3 {
		if got := post(proxy, "hello"); got.Code != http.StatusOK || got.Body.String() != "hello" {
			t.Fatalf("request %d: got %d %q, want the live copy", n, got.Code, got.Body)
		}
	}
}

func TestUnreachableNodeIsAskedLast(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	dead := closedAddr(t)
	remote := edgeTo(dead, addrOf(backend)).Remote
	remote.Unreachable(dead)
	for range 4 {
		up, down := remote.Pick("app.example.com")
		if len(up) != 1 || up[0] != addrOf(backend) || len(down) != 1 || down[0] != dead {
			t.Fatalf("got %v then %v", up, down)
		}
	}
	remote.Reached(dead)
	if up, _ := remote.Pick("app.example.com"); len(up) != 2 {
		t.Fatalf("still avoided once reached: %v", up)
	}
}

func TestPeerUnservedHostGoesToTheNextNode(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	left, runs := peerNode(""), peerNode(addrOf(backend))
	defer left.Close()
	defer runs.Close()
	proxy := edgeTo(addrOf(left), addrOf(runs))
	for n := range 4 {
		got := visit(proxy, http.MethodGet, "https://app.example.com/", "203.0.113.5:4000", nil)
		if got.Code != http.StatusOK || got.Body.String() != "app" {
			t.Fatalf("request %d: got %d %q", n, got.Code, got.Body)
		}
	}
	// Known by now not to serve it, so a body isn't spent on it.
	for n := range 4 {
		if got := post(proxy, "hello"); got.Code != http.StatusOK {
			t.Fatalf("post %d: got %d", n, got.Code)
		}
	}
}

func TestUnservedEverywhereIsNotFound(t *testing.T) {
	left := peerNode("")
	defer left.Close()
	got := visit(edgeTo(addrOf(left)), http.MethodGet, "https://app.example.com/", "203.0.113.5:4000", nil)
	if got.Code != http.StatusNotFound || got.Header().Get(xMeridianUnserved) != "" {
		t.Fatalf("got %d %v", got.Code, got.Header())
	}
}

// An app's own 404 is its answer, even one dressed as a peer's.
func TestAppNotFoundStands(t *testing.T) {
	asked := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Header().Set(xMeridianUnserved, "1")
		http.NotFound(w, r)
	}))
	defer backend.Close()
	one, two := peerNode(addrOf(backend)), peerNode(addrOf(backend))
	defer one.Close()
	defer two.Close()
	got := visit(edgeTo(addrOf(one), addrOf(two)), http.MethodGet, "https://app.example.com/", "203.0.113.5:4000", nil)
	if got.Code != http.StatusNotFound || asked != 1 || got.Header().Get(xMeridianUnserved) != "" {
		t.Fatalf("got %d after %d tries, headers %v", got.Code, asked, got.Header())
	}
}

// A peer not yet upgraded answers a plain 404, which an edge passes on as before; an old edge gets
// the same 404 from an upgraded peer.
func TestUnservedBesideOldProxies(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if got := visit(edgeTo(addrOf(old)), http.MethodGet, "https://app.example.com/", "203.0.113.5:4000", nil); got.Code != http.StatusNotFound {
		t.Fatalf("an old peer: got %d", got.Code)
	}
	upgraded := peerNode("")
	defer upgraded.Close()
	response, err := http.Get(upgraded.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound || response.Header.Get(xMeridianUnserved) == "" {
		t.Fatalf("an upgraded peer: got %d %v", response.StatusCode, response.Header)
	}
}
