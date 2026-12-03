package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func pinOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	cert, err := x509.ParseCertificate(srv.TLS.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestPinnedClientsTrustOnlyThePin(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	other := "sha256//" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	for name, client := range map[string]func(string) *http.Client{"snapshot": newSnapshotClient, "line": newLineClient} {
		res, err := client(pinOf(t, srv)).Get(srv.URL)
		if err != nil {
			t.Fatalf("%s, right pin: %v", name, err)
		}
		res.Body.Close()
		if _, err := client(other).Get(srv.URL); err == nil || !strings.Contains(err.Error(), "doesn't match the pin") {
			t.Fatalf("%s, other pin: err = %v", name, err)
		}
		if _, err := client("").Get(srv.URL); err == nil {
			t.Fatalf("%s, no pin: trusted a self-signed certificate", name)
		}
	}
}
