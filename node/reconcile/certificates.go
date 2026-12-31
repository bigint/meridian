package reconcile

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/bigint/meridian/proto"
)

// certificateStore is where an edge's proxy keeps its certificates.
type certificateStore interface {
	Certificates() ([]proto.CertRef, error)
	PutCertificate(proto.Certificate) error
	DropCertificate(name string) error
}

// syncCertificates makes the proxy hold what Meridian wants: it fetches only a name the proxy
// lacks or holds at another serial, and drops what Meridian no longer wants. One that fails is
// logged and tried again next pass; the others go on.
func syncCertificates(store certificateStore, want []proto.CertRef, fetch func(name string) (proto.Certificate, error)) error {
	held, err := store.Certificates()
	if err != nil {
		return fmt.Errorf("%w: %w", errProxyUnasked, err)
	}
	have := make(map[string]string, len(held))
	for _, ref := range held {
		have[ref.Name] = ref.Serial
	}
	wanted := make(map[string]bool, len(want))
	var failures []error
	for _, ref := range want {
		wanted[ref.Name] = true
		if serial, ok := have[ref.Name]; ok && serial == ref.Serial {
			continue
		}
		certificate, err := fetch(ref.Name)
		if err == nil {
			err = store.PutCertificate(certificate)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref.Name, err))
			continue
		}
		slog.Info("certificate taken", "domain", ref.Name)
	}
	for name := range have {
		if wanted[name] {
			continue
		}
		if err := store.DropCertificate(name); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

// errProxyUnasked: the proxy didn't say what it holds, so nothing was fetched for it.
var errProxyUnasked = errors.New("not looked at")

// errNoCertificate: Meridian has none of that name for this server now.
var errNoCertificate = errors.New("Meridian has no such certificate")

// FetchCertificate asks Meridian for one certificate and its key.
func (a *meridianAPI) FetchCertificate(ctx context.Context, name string) (proto.Certificate, error) {
	var out proto.Certificate
	path := proto.CertificatesPath + url.PathEscape(name)
	request, err := a.Meridian.Request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return out, proto.NewSendError(http.MethodGet, path, err)
	}
	response, err := apiSend(a.Meridian, request, http.MethodGet, path)
	if err != nil {
		return out, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return out, errNoCertificate
	}
	if err := apiSuccess(response, http.MethodGet, path); err != nil {
		return out, err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, certificateMax))
	if err != nil {
		return out, proto.NewSendError(http.MethodGet, path, err)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, fmt.Errorf("read the certificate of %s: %w", name, err)
	}
	if out.Name != name {
		return out, fmt.Errorf("Meridian sent the certificate of %q", out.Name)
	}
	return out, nil
}

// A chain and its key are a few KiB.
const certificateMax = 1 << 20

// SyncCertificates keeps the proxy holding the certificates Meridian names: none off an edge.
// Looked at when the desired state moves, and every certificatesEvery to retry a failure.
func (n *node) SyncCertificates(desired *proto.Desired) {
	if n.CertificatesFor == desired.Revision && time.Since(n.CertificatesAt) < certificatesEvery {
		return
	}
	err := syncCertificates(n.Proxy(), desired.Certificates, func(name string) (proto.Certificate, error) {
		return n.API.FetchCertificate(n.Shutdown, name)
	})
	if err != nil {
		slog.Warn("certificates: " + err.Error())
	}
	// A proxy just starting has them next pass: until then it serves its own certificate, which no
	// browser takes.
	if errors.Is(err, errProxyUnasked) && len(desired.Certificates) > 0 {
		return
	}
	// Any other failure is tried again in a minute, or sooner if the desired state moves.
	n.CertificatesAt = time.Now()
	n.CertificatesFor = desired.Revision
}

const certificatesEvery = time.Minute
