// Package tlsconf wires Torii's automatic certificates and the plain-HTTP
// redirect to HTTPS.
package tlsconf

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"golang.org/x/crypto/acme/autocert"

	"github.com/bigint/meridian/torii/internal/router"
)

// Manager returns a certificate manager that caches in cacheDir and issues
// only for the hosts of services that currently have TLS enabled.
func Manager(t *router.Table, cacheDir string) *autocert.Manager {
	return &autocert.Manager{
		Prompt: autocert.AcceptTOS,
		Cache:  autocert.DirCache(cacheDir),
		HostPolicy: func(_ context.Context, host string) error {
			if slices.Contains(t.TLSHosts(), router.NormalizeHost(host)) {
				return nil
			}
			return fmt.Errorf("tlsconf: host %q is not a TLS service", host)
		},
	}
}

// Certificates picks the certificate for a TLS hello: managed's for a host
// with TLS on, and fallback for the rest, such as a hello with no name (a
// bare IP) or a host Torii doesn't issue for. That is how Meridian answers
// on its IP with a self-signed certificate its servers pin. With no
// fallback every hello goes to managed.
func Certificates(t *router.Table, managed func(*tls.ClientHelloInfo) (*tls.Certificate, error), fallback *tls.Certificate) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if fallback == nil || slices.Contains(t.TLSHosts(), router.NormalizeHost(hello.ServerName)) {
			return managed(hello)
		}
		return fallback, nil
	}
}

// Redirect answers requests for TLS services with a 308 to the same URL on
// https and hands everything else, and ACME HTTP-01 challenges, to next.
func Redirect(t *router.Table, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
			next.ServeHTTP(w, r)
			return
		}
		svc, _, ok := t.Lookup(r.Host)
		if !ok || !svc.TLS {
			next.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, "https://"+router.NormalizeHost(r.Host)+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}
