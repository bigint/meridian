package auth

import (
	"net/http"
	"strings"
)

// SessionToken is the session cookie's value, from the first `Cookie` header that has one.
func SessionToken(headers http.Header) (string, bool) {
	return cookieValue(headers, cookie)
}

// cookieValue is the first cookie called name.
func cookieValue(headers http.Header, name string) (string, bool) {
	for _, header := range headers.Values("Cookie") {
		if !visibleASCII(header) {
			continue
		}
		for pair := range strings.SplitSeq(header, ";") {
			n, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if ok && n == name {
				return strings.Trim(value, `"`), true
			}
		}
	}
	return "", false
}

// visibleASCII says whether a header value reads as text: visible ASCII, spaces and tabs.
func visibleASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b != '\t' && (b < 0x20 || b > 0x7e) {
			return false
		}
	}
	return true
}
