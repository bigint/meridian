package acme

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/outbound"
)

const (
	pointedTimeout   = 10 * time.Second
	pointedRedirects = 2
	// An edge answers its id, 36 bytes.
	pointedBodyMax = 64
)

// PointedClient asks a domain for its edge's id: plain HTTP, following up to two redirects (a CDN
// in front may send it to HTTPS), and taking any certificate, as the domain may have none yet. A
// domain may point at an edge's private address, but never at Meridian's own host.
func PointedClient() *http.Client {
	return &http.Client{
		Timeout: pointedTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DialContext:       outbound.DialPrivate,
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the answer is checked, not the certificate
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > pointedRedirects {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// Pointed is whether name reaches one of Meridian's servers: its health path answers one of ids.
// Asked by HTTP, not DNS, so a domain behind its owner's CDN counts.
func Pointed(ctx context.Context, client *http.Client, name string, ids map[uuid.UUID]bool) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+name+proto.EdgeHealthPath, nil)
	if err != nil {
		return false
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, pointedBodyMax))
	if err != nil || response.StatusCode != http.StatusOK {
		return false
	}
	id, err := uuid.Parse(strings.TrimSpace(string(body)))
	return err == nil && ids[id]
}
