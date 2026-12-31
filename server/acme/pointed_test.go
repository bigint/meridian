package acme

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// via sends every request the client makes to server, whatever its host.
func via(server *httptest.Server) *http.Client {
	client := PointedClient()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, server.Listener.Addr().String())
	}
	transport.DialTLSContext = nil
	return client
}

var ours = uuid.MustParse("0193f5a2-0000-7000-8000-00000000000a")

func TestPointedAcceptsOurID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != proto.EdgeHealthPath || r.Host != "shop.example.com" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(ours.String() + "\n"))
	}))
	defer server.Close()
	if !Pointed(context.Background(), via(server), "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("a domain answering our id wasn't counted")
	}
}

func TestPointedRejectsOtherID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(uuid.NewString()))
	}))
	defer server.Close()
	if Pointed(context.Background(), via(server), "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("another install's id was counted")
	}
}

func TestPointedRejectsNotFound(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	if Pointed(context.Background(), via(server), "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("a 404 was counted")
	}
}

func TestPointedFollowsTwoRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("hop") {
		case "":
			http.Redirect(w, r, proto.EdgeHealthPath+"?hop=1", http.StatusMovedPermanently)
		case "1":
			http.Redirect(w, r, proto.EdgeHealthPath+"?hop=2", http.StatusPermanentRedirect)
		default:
			w.Write([]byte(ours.String()))
		}
	}))
	defer server.Close()
	if !Pointed(context.Background(), via(server), "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("two redirects weren't followed")
	}
}

func TestPointedStopsAfterThreeRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, proto.EdgeHealthPath+"?again="+uuid.NewString(), http.StatusFound)
	}))
	defer server.Close()
	if Pointed(context.Background(), via(server), "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("a redirect loop was counted")
	}
}

func TestPointedSkipsTLSVerify(t *testing.T) {
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(ours.String()))
	}))
	defer tlsServer.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tlsServer.URL+proto.EdgeHealthPath, http.StatusMovedPermanently)
	}))
	defer plain.Close()
	client := PointedClient()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		if address == "shop.example.com:80" {
			address = plain.Listener.Addr().String()
		}
		return d.DialContext(ctx, network, address)
	}
	if !Pointed(context.Background(), client, "shop.example.com", map[uuid.UUID]bool{ours: true}) {
		t.Fatal("a self-signed HTTPS hop wasn't followed")
	}
}

// A domain can't have Meridian ask its own host.
func TestPointedRefusesThisHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(ours.String()))
	}))
	defer server.Close()
	if Pointed(context.Background(), PointedClient(), server.Listener.Addr().String(), map[uuid.UUID]bool{ours: true}) {
		t.Fatal("asked its own host")
	}
}
