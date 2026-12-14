package reconcile

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// edgeAt serves the health path on a port-80-less test server; probeOne is pointed at it by a
// client that dials the test server for any address.
func edgeAt(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewProber().client
	client.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server.Listener.Addr().String())
		},
	}
	return client
}

func target() proto.ProbeTarget {
	return proto.ProbeTarget{Server: uuid.MustParse("0193f5a2-0000-7000-8000-000000000001"), Address: netip.MustParseAddr("203.0.113.9")}
}

func TestProbeOK(t *testing.T) {
	tg := target()
	client := edgeAt(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != proto.EdgeHealthPath {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(tg.Server.String()))
	})
	if !probeOne(context.Background(), client, tg) {
		t.Fatal("probe failed against an edge answering its id")
	}
}

func TestProbeWrongIDFails(t *testing.T) {
	client := edgeAt(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(uuid.NewString()))
	})
	if probeOne(context.Background(), client, target()) {
		t.Fatal("probe passed against another server's id")
	}
}

func TestProbeRedirectFails(t *testing.T) {
	client := edgeAt(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/", http.StatusPermanentRedirect)
	})
	if probeOne(context.Background(), client, target()) {
		t.Fatal("probe passed on a redirect")
	}
}

func TestProbeTimeoutFails(t *testing.T) {
	client := edgeAt(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	})
	client.Timeout = 50 * time.Millisecond
	if probeOne(context.Background(), client, target()) {
		t.Fatal("probe passed past its timeout")
	}
}

func TestProbeAllKeepsOrder(t *testing.T) {
	tg := target()
	client := edgeAt(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(tg.Server.String()))
	})
	other := proto.ProbeTarget{Server: uuid.New(), Address: tg.Address}
	results := probeAll(context.Background(), client, []proto.ProbeTarget{tg, other})
	if len(results) != 2 || !results[0].OK || results[1].OK || results[1].Target != other.Server {
		t.Fatalf("got %+v", results)
	}
}
