package registry

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/outbound"
)

const digest = "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// lan is a client where every name is served by handler, and resolves as names says.
func lan(t *testing.T, names map[string]string, handler http.HandlerFunc) (*http.Client, *[]string) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	reached := &[]string{}
	client := server.Client()
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig.InsecureSkipVerify = true
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(address)
		if err := outbound.Allowed(ctx, host, netip.MustParseAddr(names[host])); err != nil {
			return nil, err
		}
		*reached = append(*reached, host)
		var d net.Dialer
		return d.DialContext(ctx, network, server.Listener.Addr().String())
	}
	return client, reached
}

func TestPinReachesPrivateRegistry(t *testing.T) {
	client, _ := lan(t, map[string]string{"registry.lan": "192.168.1.9"}, func(w http.ResponseWriter, r *http.Request) {
		// Its own sign-in is on the same host.
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"token":"t"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer t" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="https://registry.lan:5000/token"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set(contentDigest, digest)
	})
	pinned, err := Pin(context.Background(), client, "registry.lan:5000/shop:1", nil)
	if err != nil || pinned != "registry.lan:5000/shop:1@"+digest {
		t.Fatalf("%q, %v", pinned, err)
	}
}

// A public registry can't use Meridian to reach into the private network.
func TestPinStaysOutOfPrivateNetwork(t *testing.T) {
	names := map[string]string{"registry.example.com": "203.0.114.1", "inside.lan": "10.0.0.5"}
	for name, answer := range map[string]http.HandlerFunc{
		"realm": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="https://inside.lan/token"`)
			w.WriteHeader(http.StatusUnauthorized)
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://inside.lan/", http.StatusTemporaryRedirect)
		},
	} {
		client, reached := lan(t, names, answer)
		_, err := Pin(context.Background(), client, "registry.example.com/shop:1", nil)
		if err == nil || !strings.Contains(err.Error(), "isn't an address Meridian sends requests to") {
			t.Errorf("%s: %v", name, err)
		}
		for _, host := range *reached {
			if host == "inside.lan" {
				t.Errorf("%s: reached inside.lan", name)
			}
		}
	}
}
