// Package tlsconf wires Torii's automatic certificates and the plain-HTTP
// redirect to HTTPS.
package tlsconf

import (
	"context"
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
