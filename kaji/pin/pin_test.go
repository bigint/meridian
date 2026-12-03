package pin

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serverPin(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	cert, err := x509.ParseCertificate(srv.TLS.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestPinnedClientAcceptsItsCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	res, err := Client(serverPin(t, srv)).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

func TestPinnedClientRefusesOtherCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	other := "sha256//" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	_, err := Client(other).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "doesn't match the pin") {
		t.Fatalf("err = %v, want a pin mismatch", err)
	}
}

func TestUnpinnedClientUsesSystemRoots(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	// httptest's certificate isn't in the system roots.
	if _, err := Client("").Get(srv.URL); err == nil {
		t.Fatal("an unpinned client trusted a self-signed certificate")
	}
}

func TestClientRefusesAMalformedPin(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if _, err := Client("md5//xyz").Get(srv.URL); err == nil || !strings.Contains(err.Error(), "sha256//") {
		t.Fatalf("err = %v, want a malformed pin error", err)
	}
}
