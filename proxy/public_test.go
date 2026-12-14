package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/bigint/meridian/proto"
)

const serverID = "0193f5a2-0000-7000-8000-00000000000b"

// publicProxy is a public proxy routing app.example.com to backend.
func publicProxy(t *testing.T, backend *httptest.Server, tls bool, meridian string) *Proxy {
	t.Helper()
	table := newTable()
	target := strings.TrimPrefix(backend.URL, "http://")
	table.Swap(proto.Service{Name: "app", Target: target, Hosts: []string{"app.example.com"}})
	proxy := newProxy(table, newHop(nil, "edge-1"), newTransport(), newAccessLog(newStdout()), Anyone{})
	proxy.Remote = newRemote()
	proxy.Side = newSide(proto.Peering{Server: serverID, Meridian: meridian})
	proxy.Challenges = newChallengeClient()
	proxy.Public = true
	proxy.TLS = tls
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

func TestPublicHTTPRedirectsToHTTPS(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	got := visit(publicProxy(t, backend, false, ""), http.MethodPost, "http://app.example.com/a?b=1", "203.0.113.5:4000", nil)
	if got.Code != http.StatusPermanentRedirect || got.Header().Get("Location") != "https://app.example.com/a?b=1" {
		t.Fatalf("got %d %q", got.Code, got.Header().Get("Location"))
	}
}

func TestPublicHTTPUnknownHostIsNotFound(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	got := visit(publicProxy(t, backend, false, ""), http.MethodGet, "http://other.example.com/", "203.0.113.5:4000", nil)
	if got.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404 for a host Meridian doesn't serve", got.Code)
	}
}

func TestPublicHealthAnswersServerID(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	for _, tls := range []bool{false, true} {
		got := visit(publicProxy(t, backend, tls, ""), http.MethodGet, "http://anything.example.com"+proto.EdgeHealthPath, "203.0.113.5:4000", nil)
		if got.Code != http.StatusOK || got.Body.String() != serverID {
			t.Fatalf("tls %v: got %d %q", tls, got.Code, got.Body.String())
		}
	}
}

func TestPublicChallengeAskedOfMeridian(t *testing.T) {
	meridian := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/acme/challenge/tok_en-1" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "tok_en-1.thumb")
	}))
	defer meridian.Close()
	backend := echoHeaders()
	defer backend.Close()
	proxy := publicProxy(t, backend, false, meridian.URL)
	got := visit(proxy, http.MethodGet, "http://app.example.com/.well-known/acme-challenge/tok_en-1", "198.51.100.1:5000", nil)
	if got.Code != http.StatusOK || got.Body.String() != "tok_en-1.thumb" {
		t.Fatalf("got %d %q", got.Code, got.Body.String())
	}
	got = visit(proxy, http.MethodGet, "http://app.example.com/.well-known/acme-challenge/../../etc", "198.51.100.1:5000", nil)
	if got.Code != http.StatusNotFound {
		t.Fatalf("a bad token: got %d", got.Code)
	}
}

func TestPublicChallengeMeridianDown(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	proxy := publicProxy(t, backend, false, "http://127.0.0.1:1")
	got := visit(proxy, http.MethodGet, "http://app.example.com/.well-known/acme-challenge/abc", "198.51.100.1:5000", nil)
	if got.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", got.Code)
	}
}

func TestPublicIgnoresVisitorForwardingHeaders(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	got := visit(publicProxy(t, backend, true, ""), http.MethodGet, "https://app.example.com/", "203.0.113.5:4000", map[string]string{
		xForwardedFor:   "1.1.1.1",
		xForwardedProto: "http",
		cfConnectingIP:  "1.1.1.1",
	})
	if got.Code != http.StatusOK {
		t.Fatalf("got %d", got.Code)
	}
	if v := got.Header().Get("Got-" + xForwardedFor); v != "203.0.113.5" {
		t.Errorf("X-Forwarded-For: got %q", v)
	}
	if v := got.Header().Get("Got-" + xRealIP); v != "203.0.113.5" {
		t.Errorf("X-Real-Ip: got %q", v)
	}
	if v := got.Header().Get("Got-" + xForwardedProto); v != "https" {
		t.Errorf("X-Forwarded-Proto: got %q", v)
	}
	if v := got.Header().Get("Got-" + cfConnectingIP); v != "" {
		t.Errorf("a forged CF-Connecting-IP reached the app: %q", v)
	}
}

func TestPublicBelievesCloudflare(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	// Flexible mode: Cloudflare reaches port 80, having taken the visitor over HTTPS.
	got := visit(publicProxy(t, backend, false, ""), http.MethodGet, "http://app.example.com/", "162.158.1.2:4000", map[string]string{
		xForwardedFor:   "192.0.2.7",
		xForwardedProto: "https",
		cfConnectingIP:  "192.0.2.7",
	})
	if got.Code != http.StatusOK {
		t.Fatalf("got %d, want Cloudflare's HTTPS visitor served, not redirected", got.Code)
	}
	if v := got.Header().Get("Got-" + xRealIP); v != "192.0.2.7" {
		t.Errorf("X-Real-Ip: got %q, want Cloudflare's visitor", v)
	}
	if v := got.Header().Get("Got-" + xForwardedProto); v != "https" {
		t.Errorf("X-Forwarded-Proto: got %q", v)
	}
}

func TestFromCloudflare(t *testing.T) {
	for addr, want := range map[string]bool{
		"162.158.1.2":       true,
		"2606:4700::1":      true,
		"::ffff:104.16.0.1": true,
		"203.0.113.5":       false,
		"10.0.0.1":          false,
		"2001:db8::1":       false,
	} {
		if got := fromCloudflare(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}

func TestCertStorePicksByName(t *testing.T) {
	dir := t.TempDir()
	store, err := newCertStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	chain, key := testCertificate(t, "app.example.com")
	if err := store.Put(proto.Certificate{Name: "app.example.com", Serial: "1", ChainPEM: chain, KeyPEM: key}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(&tls.ClientHelloInfo{ServerName: "App.Example.com."})
	if err != nil || got == store.fallback {
		t.Fatalf("got the fallback for a held name (err %v)", err)
	}
	got, _ = store.Get(&tls.ClientHelloInfo{ServerName: "other.example.com"})
	if got != store.fallback {
		t.Fatal("a name with none didn't get the fallback")
	}
	// A restart serves what was kept.
	again, err := newCertStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if refs := again.Refs(); len(refs) != 1 || refs[0] != (proto.CertRef{Name: "app.example.com", Serial: "1"}) {
		t.Fatalf("after a restart: %v", refs)
	}
	if err := again.Drop("app.example.com"); err != nil || len(again.Refs()) != 0 {
		t.Fatalf("drop: %v %v", err, again.Refs())
	}
}

func TestCertStoreRefusesBadNames(t *testing.T) {
	store, err := newCertStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chain, key := testCertificate(t, "app.example.com")
	for _, name := range []string{"../evil", "a/b", "", "UPPER.example.com"} {
		if err := store.Put(proto.Certificate{Name: name, Serial: "1", ChainPEM: chain, KeyPEM: key}); err == nil {
			t.Errorf("%q was kept", name)
		}
	}
}
