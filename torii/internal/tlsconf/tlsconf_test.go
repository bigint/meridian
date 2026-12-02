package tlsconf

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bigint/meridian/torii/internal/router"
)

func table() *router.Table {
	t := router.NewTable()
	t.Swap(router.Service{Name: "secure", Target: "127.0.0.1:1", Hosts: []string{"shop.test"}, TLS: true})
	t.Swap(router.Service{Name: "plain", Target: "127.0.0.1:1", Hosts: []string{"plain.test"}})
	return t
}

func TestHostPolicy(t *testing.T) {
	m := Manager(table(), t.TempDir())
	if err := m.HostPolicy(nil, "shop.test"); err != nil {
		t.Errorf("tls host refused: %v", err)
	}
	for _, h := range []string{"plain.test", "other.test"} {
		if err := m.HostPolicy(nil, h); err == nil {
			t.Errorf("%s allowed", h)
		}
	}
}

func TestRedirect(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Redirect(table(), next)
	do := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+host+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := do("shop.test", "/a?b=1")
	if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "https://shop.test/a?b=1" {
		t.Errorf("tls: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := do("plain.test", "/a"); w.Code != http.StatusTeapot {
		t.Errorf("plain: %d", w.Code)
	}
	if w := do("shop.test", "/.well-known/acme-challenge/x"); w.Code != http.StatusTeapot {
		t.Errorf("acme: %d", w.Code)
	}
}
