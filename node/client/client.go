// Package client is what the node's parts share to talk to Meridian: the user agent, the waits
// between tries, how a refusal reads, and the control socket.
package client

import (
	"encoding/json/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

// HostProc is the host's /proc, mounted into the node's container.
const HostProc = "/host/proc"

// MaxBackoff is the longest the node waits before trying Meridian again.
const MaxBackoff = 5 * time.Minute

const (
	maxAnswer = 64 << 10
	maxReason = 200
)

// UserAgent names this program and its release in every request to Meridian.
func UserAgent() string {
	return "meridian-node/" + proto.Version()
}

// RetryAfter is a `Retry-After` in seconds; an empty or unreadable one is zero.
func RetryAfter(value string) time.Duration {
	secs, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	if secs >= uint64(MaxBackoff/time.Second) {
		return MaxBackoff
	}
	return time.Duration(secs) * time.Second
}

// ReadAnswer is the start of an answer's body; nil when it cannot be read.
func ReadAnswer(response *http.Response) []byte {
	body, err := proto.ReadBody(response, maxAnswer)
	if err != nil {
		return nil
	}
	return body
}

// RefusalReason is the errors Meridian listed, or else the body as text, cut short.
func RefusalReason(body []byte) string {
	var answer struct {
		Errors []string `json:"errors"`
	}
	reason := strings.ToValidUTF8(string(body), "�")
	if err := json.Unmarshal(body, &answer); err == nil && answer.Errors != nil {
		reason = strings.Join(answer.Errors, "; ")
	}
	return strings.TrimSpace(proto.Cut(strings.TrimSpace(reason), maxReason))
}

// Status writes an HTTP status as `401 Unauthorized`.
func Status(code int) string {
	return strings.TrimSpace(strconv.Itoa(code) + " " + http.StatusText(code))
}
