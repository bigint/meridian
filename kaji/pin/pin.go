// Package pin makes HTTPS clients that trust one certificate key, so a
// server can reach a Meridian on a bare IP or a self-signed certificate
// without trusting anyone else.
package pin

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Client is an HTTP client for Meridian. An empty pin trusts the system
// roots. Otherwise pin is "sha256//" and the standard base64 of the SHA-256
// of the leaf certificate's SubjectPublicKeyInfo, and only that key is
// trusted, whatever the name or issuer.
func Client(pin string) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = TLSConfig(pin)
	return &http.Client{Transport: t, Timeout: 60 * time.Second}
}

// TLSConfig trusts only the key pin names; nil, the system roots, when pin
// is empty.
func TLSConfig(pin string) *tls.Config {
	if pin == "" {
		return nil
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // verified below, by the pin alone
		VerifyConnection:   func(cs tls.ConnectionState) error { return check(pin, cs) },
	}
}

// Valid reports whether pin is "sha256//" and the base64 of a SHA-256.
func Valid(pin string) error {
	b64, ok := strings.CutPrefix(pin, "sha256//")
	if raw, err := base64.StdEncoding.DecodeString(b64); !ok || err != nil || len(raw) != sha256.Size {
		return fmt.Errorf("MERIDIAN_PIN must be sha256// and the base64 of a SHA-256, got %q", pin)
	}
	return nil
}

func check(pin string, cs tls.ConnectionState) error {
	if err := Valid(pin); err != nil {
		return err
	}
	if len(cs.PeerCertificates) == 0 {
		return errors.New("meridian sent no certificate")
	}
	if got := Of(cs.PeerCertificates[0]); got != pin {
		return fmt.Errorf("meridian's certificate is %s, which doesn't match the pin %s", got, pin)
	}
	return nil
}

// Of is the pin of cert, for printing.
func Of(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}
