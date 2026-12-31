package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	xForwardedFor   = "X-Forwarded-For"
	xForwardedHost  = "X-Forwarded-Host"
	xForwardedProto = "X-Forwarded-Proto"
	xRealIP         = "X-Real-Ip"
	cfConnectingIP  = "Cf-Connecting-Ip"
	cfIPCountry     = "Cf-Ipcountry"
	cfRay           = "Cf-Ray"
)

// xMeridianUnserved marks a peer listener's 404 for a host its node doesn't serve, so an edge whose
// routes are behind tries the next node. The status stays 404: an edge that doesn't know the header
// passes that on.
const xMeridianUnserved = "X-Meridian-Unserved"

var hopByHop = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

// requestPathAndQuery is the request target as sent, path and query, with no scheme or
// authority: `/` when an absolute target has no path.
func requestPathAndQuery(r *http.Request) string {
	raw := r.RequestURI
	if strings.HasPrefix(raw, "/") || raw == "*" {
		return raw
	}
	_, rest, found := strings.Cut(raw, "://")
	if !found {
		return "/"
	}
	start := strings.IndexAny(rest, "/?")
	if start < 0 {
		return "/"
	}
	rest = rest[start:]
	if strings.HasPrefix(rest, "?") {
		return "/" + rest
	}
	return rest
}

// upstreamURL sends pathAndQuery, as it came, to target.
func upstreamURL(pathAndQuery, target string) (*url.URL, error) {
	parsed, err := url.Parse("http://" + target)
	if err != nil {
		return nil, err
	}
	if parsed.Host != target || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" {
		return nil, fmt.Errorf("invalid authority %q", target)
	}
	upstream := &url.URL{Scheme: "http", Host: target}
	if !strings.HasPrefix(pathAndQuery, "//") {
		// Sent verbatim as the request target.
		upstream.Opaque = pathAndQuery
		return upstream, nil
	}
	// An opaque `//…` would read as an authority, so this one goes as a path.
	path, query, hasQuery := strings.Cut(pathAndQuery, "?")
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return nil, err
	}
	upstream.Path = decoded
	upstream.RawPath = path
	upstream.RawQuery = query
	upstream.ForceQuery = hasQuery && query == ""
	return upstream, nil
}

// upgradeProtocol is the protocol an HTTP/1.1 request asks to switch to.
func upgradeProtocol(r *http.Request) (string, bool) {
	if r.ProtoMajor != 1 || r.ProtoMinor != 1 || !listHas(r.Header, "Connection", "upgrade") {
		return "", false
	}
	values := r.Header.Values("Upgrade")
	if len(values) == 0 {
		return "", false
	}
	return values[0], true
}

func removeHopByHop(headers http.Header) {
	for _, value := range headers.Values("Connection") {
		if !visibleASCII(value) {
			continue
		}
		for name := range strings.SplitSeq(value, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range hopByHop {
		headers.Del(name)
	}
}

func listHas(headers http.Header, name, token string) bool {
	for _, value := range headers.Values(name) {
		if !visibleASCII(value) {
			continue
		}
		for _, item := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(item), token) {
				return true
			}
		}
	}
	return false
}

// joinedHeader is every readable value of name, joined; ok is false when there is none.
func joinedHeader(headers http.Header, name string) (string, bool) {
	var values []string
	for _, value := range headers.Values(name) {
		if visibleASCII(value) {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return "", false
	}
	return strings.Join(values, ", "), true
}

// firstHeader is the first value of name, or "" when it is missing or not visible ASCII.
func firstHeader(headers http.Header, name string) string {
	values := headers.Values(name)
	if len(values) == 0 || !visibleASCII(values[0]) {
		return ""
	}
	return values[0]
}

func protoVersion(r *http.Request) string {
	if r.ProtoMajor == 1 && r.ProtoMinor == 0 {
		return "HTTP/1.0"
	}
	return "HTTP/1.1"
}

// visibleASCII is whether a header value reads as text: visible ASCII and tabs only.
func visibleASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b < 32 || b >= 127) && b != '\t' {
			return false
		}
	}
	return true
}

// validHeaderValue is whether value may be sent as a header value: no control characters
// but tabs.
func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b < 32 && b != '\t') || b == 127 {
			return false
		}
	}
	return true
}
